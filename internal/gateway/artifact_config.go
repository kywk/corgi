package gateway

import (
	"context"
	"log"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

type ArtifactConfig struct {
	Backend, LocalDir, DownloadURL string
	SigningKey                     []byte           `json:"-"`
	S3                             artifact.Objects `json:"-"`
	InlineBytes, MaxBytes          int64
	TemporaryTTL, MaxTTL, LinkTTL  time.Duration
	AllowPersistent                bool
}

// Install the store before serving requests. Register downloadArtifact at the
// public DownloadURL path. Close local storage after stopping the sweeper.
func (g *Gateway) newArtifactStore(c ArtifactConfig) (*artifact.Store, func() error, error) {
	cfg := artifact.Config{
		Backend: c.Backend, S3: c.S3, DownloadURL: c.DownloadURL, SigningKey: c.SigningKey,
		InlineBytes: c.InlineBytes, MaxBytes: c.MaxBytes, TemporaryTTL: c.TemporaryTTL, MaxTTL: c.MaxTTL, LinkTTL: c.LinkTTL,
		AllowPersistent: c.AllowPersistent, Validate: validateArtifact, Authorize: g.authorizeArtifact,
	}
	closeStore := func() error { return nil }
	if c.Backend == "local" {
		local, err := artifact.OpenLocal(c.LocalDir)
		if err != nil {
			return nil, nil, err
		}
		cfg.Local = local
		closeStore = local.Close
	}
	store, err := artifact.New(g.db, cfg)
	if err != nil {
		_ = closeStore()
		return nil, nil, err
	}
	return store, closeStore, nil
}

func (g *Gateway) startArtifactSweep(ctx context.Context) {
	if g.artifacts == nil {
		return
	}
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for ctx.Err() == nil {
			if err := g.artifacts.Sweep(ctx, 100); err != nil && ctx.Err() == nil {
				log.Print("artifact cleanup failed; retry scheduled")
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}
