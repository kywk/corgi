package gateway

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errKeyRateLimited = &apiError{http.StatusTooManyRequests, "rate_limited", "Request rate limit exceeded"}

// PostgreSQL LEAST preserves the Key limit when a Project ceiling is unset.
const effectiveKeyRateLimit = `CASE WHEN matched.rate_limit_rps > 0 THEN LEAST(matched.rate_limit_rps,
	(SELECT NULLIF((limits->>'rate_limit_rps')::bigint,0) FROM gateway_projects WHERE workspace_id=matched.workspace_id AND id=matched.project_id))
	ELSE 0 END`

type keyRateLimitError struct{ retryAfter string }

func (e *keyRateLimitError) Error() string { return errKeyRateLimited.Code }
func (e *keyRateLimitError) Unwrap() error { return errKeyRateLimited }

type keyRateBucket struct {
	rps     int64
	balance float64
	updated time.Time
}

type keyRateLimiter struct {
	mu        sync.Mutex
	instances int64
	buckets   map[string]keyRateBucket
	sweepAt   time.Time
}

func newKeyRateLimiter() *keyRateLimiter {
	instances, err := strconv.ParseInt(os.Getenv("GATEWAY_INSTANCE_COUNT"), 10, 64)
	if err != nil || instances < 1 {
		instances = 1
	}
	return &keyRateLimiter{instances: instances, buckets: make(map[string]keyRateBucket)}
}

func (op *operation) limitConsumerRequest(actor principal) error {
	// Only the consumer HTTP v1 operations publish this response. Host
	// identities, node credentials and the separate A2A protocol bypass it.
	if actor.Actor.Kind != "consumer" || actor.keyRateLimitRPS == 0 || !strings.HasPrefix(op.request.URL.Path, "/v1/") {
		return nil
	}
	if retryAfter := op.gateway.keyRateLimits.take(actor.keyID, actor.keyRateLimitRPS, op.now); retryAfter != "" {
		op.gateway.metrics.observeRateLimit(actor.ProjectID)
		return &keyRateLimitError{retryAfter: retryAfter}
	}
	return nil
}

// take returns an empty delay when it admits a request. An idle bucket can be
// dropped after it has fully refilled, so retired Keys do not accumulate.
func (l *keyRateLimiter) take(id string, rps int64, now time.Time) string {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !now.Before(l.sweepAt) {
		for id, bucket := range l.buckets {
			tokensPerSecond := float64(bucket.rps) / float64(l.instances)
			if bucket.balance+now.Sub(bucket.updated).Seconds()*tokensPerSecond >= math.Ceil(tokensPerSecond) {
				delete(l.buckets, id)
			}
		}
		l.sweepAt = now.Add(time.Minute)
	}

	rate := float64(rps) / float64(l.instances)
	capacity := math.Ceil(rate)
	bucket, exists := l.buckets[id]
	if !exists || bucket.rps != rps {
		bucket = keyRateBucket{rps: rps, balance: capacity, updated: now}
	} else if now.After(bucket.updated) {
		bucket.balance = min(capacity, bucket.balance+now.Sub(bucket.updated).Seconds()*rate)
		bucket.updated = now
	}

	var delay string
	if bucket.balance >= 1 {
		bucket.balance--
	} else {
		seconds := math.Ceil((1 - bucket.balance) / rate)
		delay = strconv.FormatFloat(seconds, 'f', 0, 64)
	}
	l.buckets[id] = bucket
	return delay
}

type keyTrafficLimitInput struct {
	RateLimitRPS   json.RawMessage `json:"rate_limit_rps"`
	MaxConcurrency json.RawMessage `json:"max_concurrency"`
}

func (input keyTrafficLimitInput) validate(ceiling Policy) (rps, concurrency *int64, err error) {
	rps, err = readKeyLimit(input.RateLimitRPS, "rate_limit_rps", projectRateLimit(ceiling), true)
	if err != nil {
		return nil, nil, err
	}
	concurrency, err = readKeyLimit(input.MaxConcurrency, "max_concurrency", int64(ceiling.MaxConcurrency), false)
	return rps, concurrency, err
}

func readKeyLimit(raw json.RawMessage, field string, ceiling int64, unlimitedCeiling bool) (*int64, error) {
	if raw == nil {
		return nil, nil
	}
	var value *int64
	if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 {
		return nil, invalid(field + " must be a non-negative integer")
	}
	if *value > ceiling && !(unlimitedCeiling && ceiling == 0) {
		return nil, invalid(field + " exceeds the Project limit")
	}
	return value, nil
}

func projectRateLimit(limits Policy) int64 {
	if limits.RateLimitRPS == nil {
		return 0
	}
	return *limits.RateLimitRPS
}
