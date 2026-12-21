package artifact

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadObjectBound(t *testing.T) {
	r := strings.NewReader("12345")
	b, err := readBounded(t.Context(), io.NopCloser(r), 3)
	if !errors.Is(err, ErrStorage) || b != nil || r.Len() != 1 {
		t.Fatal(b, err, r.Len())
	}
	b, err = readBounded(t.Context(), io.NopCloser(r), 1)
	if err != nil || string(b) != "5" {
		t.Fatal(b, err)
	}
}

func TestReadObjectCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer w.Close()
	go func() {
		w.Write([]byte("partial"))
		cancel()
	}()
	b, err := readBounded(ctx, r, 32)
	if !errors.Is(err, context.Canceled) || b != nil {
		t.Fatal(b, err)
	}
}
