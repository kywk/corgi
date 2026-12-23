package controlplane

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/whippet/corgi/internal/platform/httpkit"
)

// precompressed lists sidecar files emitted by the admin build, best first.
var precompressed = []struct{ encoding, suffix string }{{"br", ".br"}, {"gzip", ".gz"}}

// cachePolicy trusts only Vite's content-hashed directory. Every other file
// keeps its name across releases and must be revalidated.
func cachePolicy(name string) string {
	if strings.HasPrefix(name, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

func openRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = fs.ErrInvalid
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// serveAsset picks a sidecar the client accepts, then the original file.
func serveAsset(w http.ResponseWriter, r *http.Request, root *os.Root, name string) error {
	f, st, err := openRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { f.Close() }()
	h := w.Header()
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		h.Set("Content-Type", t)
	}
	h.Set("Cache-Control", cachePolicy(name))
	h.Set("Vary", "Accept-Encoding")
	encoding := "identity"
	for _, c := range precompressed {
		if !httpkit.AcceptsEncoding(r, c.encoding) {
			continue
		}
		if zf, zst, err := openRegular(root, name+c.suffix); err == nil {
			f.Close()
			f, st, encoding = zf, zst, c.encoding
			h.Set("Content-Encoding", encoding)
			break
		}
	}
	h.Set("ETag", fmt.Sprintf(`W/"%x-%x-%s"`, st.ModTime().UnixNano(), st.Size(), encoding))
	http.ServeContent(&problemWriter{ResponseWriter: w}, r, name, st.ModTime(), f)
	return nil
}

// Console tells the management UI about this deployment at run time, so one
// build serves every environment.
type Console struct {
	PublicURL    string `json:"publicUrl"`
	TokenLogin   bool   `json:"tokenLogin"`
	AccountLogin bool   `json:"accountLogin"`
}

func consoleHandler(c Config) http.Handler {
	static, settings := staticHandler(c.AdminDir, c.AdminBasePath), strings.TrimSuffix(c.AdminBasePath, "/")+"/config.json"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.AdminDir == "" || r.URL.Path != settings || r.Method != http.MethodGet {
			static.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(c.Console)
	})
}

func staticHandler(dir, base string) http.Handler {
	prefix := strings.TrimSuffix(base, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail := func() { problem(w, status(404)) }
		p := r.URL.Path
		if dir == "" || p != prefix && !strings.HasPrefix(p, prefix+"/") {
			fail()
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			w.Header().Set("Allow", "GET, HEAD")
			problem(w, status(405))
			return
		}
		name := strings.TrimPrefix(strings.TrimPrefix(p, prefix), "/")
		if name == "" {
			name = "index.html"
		}
		if !fs.ValidPath(name) || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
			fail()
			return
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			fail()
			return
		}
		defer root.Close()
		err = serveAsset(w, r, root, name)
		if errors.Is(err, fs.ErrNotExist) && path.Ext(name) == "" {
			err = serveAsset(w, r, root, "index.html")
		}
		if err != nil {
			fail()
		}
	})
}
