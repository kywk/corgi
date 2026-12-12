package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"log"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

type ArtifactConfig struct {
	Backend, LocalDir, DownloadURL string
	Bucket, Region, Endpoint       string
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

// configureArtifacts derives a separate signing key and fixes download URLs
// to the advertised gateway, never a request's Host header.
func (g *Gateway) configureArtifacts(ctx context.Context, cfg Config) error {
	if cfg.PublicBaseURL == "" && cfg.Artifacts == nil {
		return nil
	}
	base := strings.TrimRight(cfg.PublicBaseURL, "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(base, "?#") || path.Clean(u.Path) != "." && path.Clean(u.Path) != u.Path {
		return errors.New("invalid gateway public HTTPS base")
	}
	if cfg.Artifacts == nil {
		return errors.New("published services require artifact storage")
	}
	g.publicBase = base
	c := *cfg.Artifacts
	c.DownloadURL = base + "/artifacts/download"
	mac := hmac.New(sha256.New, cfg.EncryptionKey)
	mac.Write([]byte("corgi/artifact/download"))
	c.SigningKey = mac.Sum(nil)
	if c.MaxBytes == 0 {
		c.MaxBytes = 16 << 20
	}
	if c.InlineBytes == 0 {
		c.InlineBytes = min(64<<10, c.MaxBytes)
	}
	if c.LinkTTL == 0 {
		c.LinkTTL = 5 * time.Minute
	}
	if c.TemporaryTTL == 0 {
		c.TemporaryTTL = time.Hour
	}
	if c.MaxTTL == 0 {
		c.MaxTTL = 30 * 24 * time.Hour
	}
	if c.Backend == "s3" && c.S3 == nil {
		c.S3, err = artifact.OpenS3(ctx, c.Bucket, c.Region, c.Endpoint)
		if err != nil {
			return err
		}
	}
	g.artifacts, g.closeArtifacts, err = g.newArtifactStore(c)
	return err
}
