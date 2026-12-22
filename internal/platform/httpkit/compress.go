package httpkit

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Smaller bodies fit in one packet and gain nothing from compression.
const compressMinBytes = 1024

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return w
}}

// AcceptsEncoding reports whether the client lists encoding without q=0.
func AcceptsEncoding(r *http.Request, encoding string) bool {
	for part := range strings.SplitSeq(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), encoding) {
			continue
		}
		q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		if !ok {
			return true
		}
		weight, err := strconv.ParseFloat(q, 64)
		return err == nil && weight > 0
	}
	return false
}

// CompressJSON gzips a response whose body is written by a single Write.
// It must not wrap streams.
func CompressJSON(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	w.Header().Add("Vary", "Accept-Encoding")
	if !AcceptsEncoding(r, "gzip") {
		return w
	}
	return &singleWriteGzip{ResponseWriter: w}
}

type singleWriteGzip struct {
	http.ResponseWriter
	status int
}

func (g *singleWriteGzip) WriteHeader(status int) {
	if status < 200 || status == http.StatusNoContent || status == http.StatusNotModified {
		g.ResponseWriter.WriteHeader(status)
		return
	}
	g.status = status
}

func (g *singleWriteGzip) Write(b []byte) (int, error) {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	body := b
	if len(b) >= compressMinBytes {
		var buf bytes.Buffer
		buf.Grow(len(b) / 4)
		z := gzipWriters.Get().(*gzip.Writer)
		z.Reset(&buf)
		_, err := z.Write(b)
		if closeErr := z.Close(); err == nil {
			err = closeErr
		}
		gzipWriters.Put(z)
		if err == nil {
			body = buf.Bytes()
			g.Header().Set("Content-Encoding", "gzip")
		}
	}
	g.Header().Set("Content-Length", strconv.Itoa(len(body)))
	g.ResponseWriter.WriteHeader(g.status)
	if _, err := g.ResponseWriter.Write(body); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (g *singleWriteGzip) Unwrap() http.ResponseWriter { return g.ResponseWriter }
