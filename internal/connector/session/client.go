package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Gateway  string  `json:"gateway"`
	Route    string  `json:"route"`
	TokenEnv string  `json:"token_env"`
	Targets  Targets `json:"targets"`
}

type link struct {
	client                                   http.Client
	endpoint, token, generation, fingerprint string
}

func (l *link) post(ctx context.Context, action string, body []byte) (*Call, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", l.endpoint+action, bytes.NewReader(body))
	if err != nil {
		return nil, ErrDenied
	}
	req.Header.Set("Authorization", "Bearer "+l.token)
	req.Header.Set("Corgi-Generation", l.generation)
	req.Header.Set("Corgi-Targets", l.fingerprint)
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, errors.New("connector unavailable")
	}
	defer resp.Body.Close()
	// Expiration can race a network pause. A conditional open can recover
	// that lease, but cannot displace a replacement or undo revocation.
	if resp.StatusCode == 409 && (action == "poll" || action == "heartbeat") {
		return nil, errors.New("connector lease lost")
	}
	if resp.StatusCode == 403 || resp.StatusCode == 409 {
		return nil, ErrDenied
	}
	if resp.StatusCode == 204 {
		if action == "open" {
			gen := resp.Header.Get("Corgi-Generation")
			if gen == "" {
				return nil, ErrDenied
			}
			l.generation = gen
		}
		return nil, nil
	}
	if action != "poll" || resp.StatusCode != 200 {
		return nil, errors.New("connector unavailable")
	}
	var c Call
	err = json.NewDecoder(io.LimitReader(resp.Body, FrameLimit)).Decode(&c)
	if err != nil || c.ID == "" || c.Deadline.After(time.Now().Add(301*time.Second)) {
		return nil, ErrDenied
	}
	return &c, nil
}

// Run initiates all network connections. A lost result is never resubmitted.
// The caller owns TLS trust. Credentials are resolved only in this process.
func Run(ctx context.Context, cfg Config, transport http.RoundTripper) error {
	u, err := url.Parse(cfg.Gateway)
	token := os.Getenv(cfg.TokenEnv)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(cfg.Gateway, "?#") || !segment.MatchString(cfg.Route) || len(token) < 32 || !cfg.Targets.Valid() {
		return ErrDenied
	}
	tokens := map[string]string{}
	for id, t := range cfg.Targets {
		if t.TokenEnv != "" {
			secret := os.Getenv(t.TokenEnv)
			if secret == "" || secret == token {
				return ErrDenied
			}
			tokens[id] = secret
		}
	}
	l := link{
		fingerprint: cfg.Targets.Fingerprint(),
		endpoint:    strings.TrimRight(cfg.Gateway, "/") + Path + cfg.Route + "/",
		token:       token,
		client:      http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	defer func() {
		if l.generation != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = l.post(closeCtx, "close", nil)
		}
	}()
	for ctx.Err() == nil {
		_, err = l.post(ctx, "open", nil)
		if err == nil {
			err = l.serve(ctx, cfg.Targets, tokens)
		}
		if errors.Is(err, ErrDenied) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (l *link) serve(parent context.Context, targets Targets, tokens map[string]string) error {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	// Keep the lease alive even when all upstream slots are busy.
	slots := make(chan struct{}, 16)
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case slots <- struct{}{}:
		case <-heartbeat.C:
			if _, err := l.post(ctx, "heartbeat", nil); err != nil {
				return err
			}
			continue
		case <-ctx.Done():
			return ctx.Err()
		}
		call, err := l.post(ctx, "poll", nil)
		if err != nil {
			return err
		}
		if call == nil {
			<-slots
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(400 * time.Millisecond):
			}
			continue
		}
		wg.Go(func() {
			defer func() { <-slots }()
			result := targets[call.Target].execute(ctx, &l.client, tokens[call.Target], *call)
			body, err := json.Marshal(result)
			if err == nil {
				_, _ = l.post(ctx, "result", body)
			}
		})
	}
}
