package events

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/platform/httpkit"
	"golang.org/x/sync/errgroup"
)

// ResolveSecret returns the active signing key for a project-scoped reference.
type ResolveSecret func(ctx context.Context, workspace, project, ref string) ([]byte, error)

func webhookClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       cmp.Or(timeout, 10*time.Second),
		Transport:     &http.Transport{DialContext: httpkit.SafeDialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Run owns a bounded pool until cancellation or a database error.
func (s Store) Run(ctx context.Context, workers int, resolve ResolveSecret) error {
	if workers < 1 || resolve == nil {
		return errors.New("workers and secret resolver required")
	}
	client := webhookClient(s.Timeout)
	defer client.CloseIdleConnections()
	return pump(ctx, workers, s.claim, func(ctx context.Context, d delivery) error {
		return s.finish(ctx, d, dispatch(ctx, client, resolve, d))
	})
}

// pump claims only what idle workers can start at once, so no leased delivery
// waits in memory and a slow endpoint occupies one worker, not the whole batch.
func pump(ctx context.Context, workers int, claim func(context.Context, int) ([]delivery, error), deliver func(context.Context, delivery) error) error {
	group, ctx := errgroup.WithContext(ctx)
	busy := make(chan struct{}, workers)
	group.Go(func() error {
		for {
			free, err := reserve(ctx, busy)
			if err != nil {
				return err
			}
			jobs, err := claim(ctx, free)
			if err != nil {
				return err
			}
			for range free - len(jobs) {
				<-busy
			}
			for _, d := range jobs {
				group.Go(func() error {
					defer func() { <-busy }()
					return deliver(ctx, d)
				})
			}
			if len(jobs) > 0 {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	})
	return group.Wait()
}

// reserve waits for one idle worker and then takes all others that are idle.
func reserve(ctx context.Context, busy chan struct{}) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case busy <- struct{}{}:
	}
	for n := 1; ; n++ {
		select {
		case busy <- struct{}{}:
		default:
			return n, nil
		}
	}
}

// status is the HTTP status of this attempt, or zero without a response.
type result struct {
	failure string
	status  int
	delay   time.Duration
}

func dispatch(ctx context.Context, client *http.Client, resolve ResolveSecret, d delivery) result {
	deadline := d.Queued.Add(24 * time.Hour)
	if !time.Now().Before(deadline) {
		return result{failure: "dead"}
	}
	r := post(ctx, client, resolve, d)
	if r.failure == "" {
		return r
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		r.failure = "dead: " + r.failure
		return r
	}
	r.delay = min(30*time.Second<<min(d.Attempts-1, 7), time.Hour, remaining.Truncate(time.Second)+time.Second)
	return r
}

// Return only sanitized failure codes. URLs and resolver errors may contain secrets.
func post(ctx context.Context, client *http.Client, resolve ResolveSecret, d delivery) result {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(client.Timeout, 10*time.Second))
	defer cancel()
	if _, err := address(d.Endpoint); err != nil {
		return result{failure: "invalid endpoint"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Endpoint, bytes.NewReader(d.Payload))
	if err != nil {
		return result{failure: "invalid request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gateway-Event-ID", d.EventID)
	if !sign(ctx, req.Header, resolve, d) {
		return result{failure: "signing key unavailable"}
	}
	resp, err := client.Do(req)
	if err != nil {
		return result{failure: "request failed"}
	}
	resp.Body.Close()
	r := result{status: resp.StatusCode}
	if resp.StatusCode/100 != 2 {
		r.failure = "HTTP " + strconv.Itoa(resp.StatusCode)
	}
	return r
}

// sign adds one signature per valid key, the current key first.
func sign(ctx context.Context, h http.Header, resolve ResolveSecret, d delivery) bool {
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	h.Set("X-Gateway-Event-Timestamp", stamp)
	for _, ref := range []string{d.SecretRef, d.PreviousRef} {
		if ref == "" {
			continue
		}
		key, err := resolve(ctx, d.Workspace, d.Project, ref)
		if err != nil || len(key) == 0 {
			if ref == d.SecretRef {
				return false
			}
			continue
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(stamp + "."))
		mac.Write(d.Payload)
		h.Add("X-Gateway-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	}
	return h.Get("X-Gateway-Signature") != ""
}
