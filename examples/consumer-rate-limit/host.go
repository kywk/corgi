// Package ratelimit demonstrates a consumer host's bounded retry for task submission.
package ratelimit

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"
)

// Submit takes a prepared task request with a stable idempotency_key and a
// client configured by the host. The request body must be replayable.
func Submit(ctx context.Context, client *http.Client, request *http.Request) (*http.Response, error) {
	response, err := client.Do(request.Clone(ctx))
	if err != nil || response.StatusCode != http.StatusTooManyRequests || request.GetBody == nil {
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
