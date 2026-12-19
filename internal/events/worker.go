package events

import (
	"bytes"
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

func webhookClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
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
	client := webhookClient()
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

type result struct {
	failure string
	delay   time.Duration
}

func dispatch(ctx context.Context, client *http.Client, resolve ResolveSecret, d delivery) result {
	deadline := d.Published.Add(24 * time.Hour)
	if !time.Now().Before(deadline) {
		return result{failure: "dead"}
	}
	failure := post(ctx, client, resolve, d)
	if failure == "" {
		return result{}
	}
	delay := min(30*time.Second<<min(d.Attempts-1, 7), time.Hour)
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return result{failure: "dead: " + failure}
	}
	return result{failure: failure, delay: min(delay, remaining.Truncate(time.Second)+time.Second)}
}

// Return only sanitized failure codes. URLs and resolver errors may contain secrets.
func post(ctx context.Context, client *http.Client, resolve ResolveSecret, d delivery) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := address(d.Endpoint); err != nil {
		return "invalid endpoint"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Endpoint, bytes.NewReader(d.Payload))
	if err != nil {
		return "invalid request"
	}
	key, err := resolve(ctx, d.Workspace, d.Project, d.SecretRef)
	if err != nil || len(key) == 0 {
		return "signing key unavailable"
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stamp + "."))
	mac.Write(d.Payload)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gateway-Event-ID", d.EventID)
	req.Header.Set("X-Gateway-Event-Timestamp", stamp)
	req.Header.Set("X-Gateway-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := client.Do(req)
	if err != nil {
		return "request failed"
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "HTTP " + strconv.Itoa(resp.StatusCode)
	}
	return ""
}
