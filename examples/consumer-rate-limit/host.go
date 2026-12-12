// Package ratelimit demonstrates a consumer host's bounded retry for task submission.
package ratelimit

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Submit sends a monthly report request to a configured HTTP+JSON publication.
// Reuse messageID for the same business operation, including after a timeout.
func Submit(ctx context.Context, client *http.Client, baseURL, token, messageID, report string) (*http.Response, error) {
	payload, err := json.Marshal(map[string]any{
		"message": map[string]any{
			"messageId": messageID, "role": "ROLE_USER",
			"parts": []any{map[string]any{"data": map[string]string{"report": report}}},
		},
	})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/message:send", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("A2A-Version", "1.0")
	request.Header.Set("Content-Type", "application/a2a+json")
	request.Header.Set("Accept", "application/a2a+json")
	response, err := client.Do(request)
	if err != nil || response.StatusCode != http.StatusTooManyRequests {
		return response, err
	}
	seconds, err := strconv.ParseUint(response.Header.Get("Retry-After"), 10, 64)
	if err != nil || seconds > math.MaxInt64/uint64(time.Second) {
		return response, nil
	}
	response.Body.Close()

	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}

	retry := request.Clone(ctx)
	retry.Body, err = request.GetBody()
	if err != nil {
		return nil, err
	}
	return client.Do(retry)
}
