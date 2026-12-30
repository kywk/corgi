package artifact

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"regexp"
	"sync"
)

// Objects is scoped to one private directory or S3 bucket/prefix. An S3 adapter
// must use the SDK's create-only PutObject, GetObject and idempotent DeleteObject.
// Get must honor ctx and return a body whose Close can interrupt Read.
// Keys are random, never supplied by the caller. Do not expose public object URLs.
type Objects interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) (io.ReadCloser, error)
	Delete(context.Context, string) error
}

type StorageConfig struct {
	Bucket, Region, Endpoint string
	Development              bool
	LocalDir                 string
}

// OpenStorage never falls back after an S3 configuration or connection failure.
func OpenStorage(ctx context.Context, c StorageConfig) (Objects, error) {
	if c.Bucket != "" || c.Endpoint != "" {
		return OpenS3(ctx, c.Bucket, c.Region, c.Endpoint)
	}
	if !c.Development || c.LocalDir == "" {
		return nil, ErrInvalid
	}
	return OpenLocal(c.LocalDir)
}

type Local struct{ root *os.Root }

// OpenLocal opens a dedicated, existing directory on a single host.
func OpenLocal(dir string) (*Local, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	slog.Warn("development only: local artifact storage is not shared between replicas")
	return &Local{r}, nil
}

func (l *Local) Close() error { return l.root.Close() }

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func (l *Local) Put(ctx context.Context, key string, b []byte) error {
	if !digestPattern.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := l.root.OpenFile(key, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if !digestPattern.MatchString(key) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.root.Open(key)
}

func (l *Local) Delete(ctx context.Context, key string) error {
	if !digestPattern.MatchString(key) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := l.root.Remove(key)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ReadObject verifies a scheduler result before exposing it to the caller.
func ReadObject(ctx context.Context, objects Objects, key, hash, media string) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if objects == nil || !digestPattern.MatchString(hash) {
		return Output{}, ErrStorage
	}
	r, err := objects.Get(ctx, key)
	if err != nil {
		if ctx.Err() != nil {
			return Output{}, ctx.Err()
		}
		return Output{}, ErrStorage
	}
	const maxSize = 32 << 20
	b, err := readBounded(ctx, r, maxSize)
	if err != nil {
		return Output{}, err
	}
	if digest(b) != hash {
		return Output{}, ErrStorage
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	return Output{Info: Info{Kind: "file", MediaType: media, Size: int64(len(b)), SHA256: hash}, Body: b}, nil
}

func readBounded(ctx context.Context, r io.ReadCloser, limit int64) ([]byte, error) {
	closeBody := sync.OnceValue(r.Close)
	stop := context.AfterFunc(ctx, func() { closeBody() })
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	stop()
	closeErr := closeBody()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || closeErr != nil || int64(len(b)) > limit {
		return nil, ErrStorage
	}
	return b, nil
}
