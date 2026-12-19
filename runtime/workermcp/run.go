// Package workermcp bridges external MCP hosts to Gateway node sessions.
package workermcp

import (
	"context"
	"io"
	"os"
)

func (f fault) Error() string { return string(f) }

// Run serves a single worker attempt (empty mode), runs a pool ("serve"),
// or connects to an existing attempt ("attach"). Configuration credentials
// and the attach socket are read from the process environment.
func Run(ctx context.Context, mode, path string, in io.ReadCloser, out io.Writer) error {
	if mode != "" && mode != "attach" && mode != "serve" {
		return invalidRequest
	}
	if mode != "serve" && (in == nil || out == nil) {
		return invalidRequest
	}
	var code fault
	if mode == "attach" {
		code = runAttach(ctx, os.Getenv(attachEnv), in, out)
	} else {
		cfg, ok := loadConfig(path, os.Getenv)
		if !ok {
			return fault("invalid_configuration")
		}
		if mode == "serve" {
			code = runServe(ctx, cfg, serveOptions{})
		} else {
			if cfg.Kind != "worker" {
				return fault("invalid_configuration")
			}
			code = runStdio(ctx, cfg, in, out)
		}
	}
	if code != "" {
		return code
	}
	return nil
}

// runStdio serves one attempt over stdio until the Gateway terminates the session.
func runStdio(ctx context.Context, cfg config, in io.ReadCloser, out io.Writer) fault {
	store, state, ok := openJournal(cfg.StateDir, cfg.journalScope())
	if !ok {
		return "state_unavailable"
	}
	defer store.close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bridge := newBridge(ctx, cfg, store, state)
	defer bridge.close()
	go func() {
		select {
		case <-bridge.lostSignal:
			cancel()
		case <-ctx.Done():
		}
	}()
	code := serveStdio(ctx, in, out, bridge)
	select {
	case <-bridge.lostSignal:
		return bridge.sessionFailure
	default:
	}
	return code
}
