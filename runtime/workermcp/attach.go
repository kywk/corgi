package workermcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

// sunPathLimit stays under the shortest sockaddr_un path (macOS: 104 bytes).
const sunPathLimit = 100

// attachPath is state_dir/attach/<attempt_id>.sock. A path too long for a unix
// socket falls back to a digest of the attempt ID.
func attachPath(dir, attempt string) string {
	path := filepath.Join(dir, attempt+".sock")
	if len(path) >= sunPathLimit {
		path = filepath.Join(dir, digest([]byte(attempt))[:16]+".sock")
	}
	return path
}

// attachServer serves one attempt on a private unix socket.
type attachServer struct {
	listener net.Listener
	path     string
	wg       sync.WaitGroup
	cancel   context.CancelFunc
}

func listenAttach(dir, attempt string) (*attachServer, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := attachPath(dir, attempt)
	_ = os.Remove(path)
	// The socket is created under a restrictive umask so it is never reachable by others.
	old := syscall.Umask(0077)
	listener, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return &attachServer{listener: listener, path: path}, nil
}

func (s *attachServer) serve(parent context.Context, host toolHost) {
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := s.listener.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer conn.Close()
				_ = serveStdio(ctx, conn, conn, host)
			}()
		}
	}()
}

// close ends every connection and removes the socket.
func (s *attachServer) close() {
	s.listener.Close()
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
	_ = os.Remove(s.path)
}

// attachHost is the daemon's view of one attempt for the host's MCP tools.
type attachHost struct {
	bridge  *bridge
	attempt string
	offer   *agentresources.Capabilities // what the daemon negotiated with the Gateway
}

func (h attachHost) invoke(ctx context.Context, name string, raw json.RawMessage) (any, fault) {
	if raw == nil {
		raw = json.RawMessage(`{}`)
	}
	args, ok := objectFields(raw)
	if !ok {
		return nil, invalidRequest
	}
	if name == checkInName {
		var offer *agentresources.Capabilities
		if len(args) != 0 {
			if offer, ok = parseResourceOffer(args["agent_resource_capabilities"]); !ok || len(args) != 1 {
				return nil, invalidRequest
			}
		}
		if !h.covers(offer) {
			return nil, invalidState
		}
		h.bridge.mu.Lock()
		defer h.bridge.mu.Unlock()
		if !h.bridge.ready.Load() || h.bridge.stateFailed {
			return nil, invalidState
		}
		return h.bridge.readiness(), ""
	}
	if name != claimName {
		attempt, _ := stringField(args["attempt_id"])
		if attempt != h.attempt {
			return nil, notFound
		}
	}
	return h.bridge.invoke(ctx, name, raw)
}

// covers reports whether the host can do everything the daemon negotiated for it.
func (h attachHost) covers(host *agentresources.Capabilities) bool {
	want := h.offer
	if want == nil {
		return true
	}
	return host != nil && host.MaxResolvedTextBytes >= want.MaxResolvedTextBytes &&
		subset(want.ManifestVersions, host.ManifestVersions) &&
		subset(want.RuntimeCapabilities, host.RuntimeCapabilities) &&
		subset(want.PackageHosts, host.PackageHosts)
}

func subset[T comparable](need, have []T) bool {
	for _, item := range need {
		if !slices.Contains(have, item) {
			return false
		}
	}
	return true
}

// runAttach joins the host's stdio to the daemon's attach socket. It holds no
// credential: everything it forwards is MCP traffic.
func runAttach(ctx context.Context, path string, stdin io.Reader, stdout io.Writer) fault {
	info, err := os.Lstat(path)
	if err != nil || !filepath.IsAbs(path) || info.Mode()&os.ModeSocket == 0 {
		return "attach_unavailable"
	}
	var dialer net.Dialer
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, err := dialer.DialContext(dialCtx, "unix", path)
	cancel()
	if err != nil {
		return "attach_unavailable"
	}
	defer conn.Close()
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(conn, stdin)
		if unix, ok := conn.(*net.UnixConn); ok {
			_ = unix.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(stdout, conn)
		done <- struct{}{}
	}()
	select {
	case <-ctx.Done():
		return ""
	case <-done:
	}
	// Give the other direction a moment to flush the last replies.
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	return ""
}
