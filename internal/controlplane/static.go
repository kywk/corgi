package controlplane

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
)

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
		f, err := root.Open(name)
		if errors.Is(err, fs.ErrNotExist) && path.Ext(name) == "" {
			name = "index.html"
			f, err = root.Open(name)
		}
		if err != nil {
			fail()
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			fail()
			return
		}
		if t := mime.TypeByExtension(path.Ext(name)); t != "" {
			w.Header().Set("Content-Type", t)
		}
		http.ServeContent(&problemWriter{ResponseWriter: w}, r, name, st.ModTime(), f)
	})
}
