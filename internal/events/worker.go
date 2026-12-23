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
	"sync"
	"time"

	"github.com/whippet/corgi/internal/platform/httpkit"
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
// There is no local queue of leased deliveries waiting for a worker.
func (s Store) Run(ctx context.Context, workers int, resolve ResolveSecret) error {
	if workers < 1 || resolve == nil {
		return errors.New("workers and secret resolver required")
	}
	client := webhookClient(s.Timeout)
	defer client.CloseIdleConnections()
	for {
		jobs, err := s.claim(ctx, workers)
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				continue
			}
		}
		var wg sync.WaitGroup
		errs := make([]error, len(jobs))
		for i, d := range jobs {
			wg.Go(func() {
				r := dispatch(ctx, client, resolve, d)
				errs[i] = s.finish(ctx, d, r)
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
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
