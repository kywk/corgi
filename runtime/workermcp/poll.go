package workermcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"time"

	"github.com/whippet/corgi/runtime"
)

// ---- Long poll ----

type pollReply struct {
	status  int
	headers http.Header
	body    []byte
	ok      bool
}

func (l *sessionLink) runPoll(ctx context.Context, opened sessionOpened) linkStep {
	wait := opened.PollWaitMax
	if wait <= 0 {
		wait = defaultPollWait
	}
	wait = min(wait, 60)
	client := *l.gateway.client
	client.Timeout = 0
	endpoint := l.gateway.rootURL() + opened.Transports.LongPoll
	var pendingSync *syncHeartbeatReq
	failSync := func(code fault) {
		if pendingSync != nil {
			pendingSync.reply <- syncHeartbeatRes{code: code}
			pendingSync = nil
		}
	}
	for ctx.Err() == nil {
		if pendingSync != nil && pendingSync.ctx.Err() != nil {
			pendingSync = nil
		}
		if pendingSync == nil {
			select {
			case req := <-l.syncReq:
				pendingSync = &req
			default:
			}
		}
		if pendingSync == nil && time.Now().After(l.nextSocket) {
			return linkStep{kind: stepSocket}
		}
		beat, ok := l.beat()
		if !ok {
			failSync(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		}
		reqWait := wait
		syncing := pendingSync != nil
		var syncDeadline <-chan struct{}
		if syncing {
			reqWait = 1
			syncDeadline = pendingSync.ctx.Done()
		}
		started := time.Now()
		pollCtx, cancel := context.WithTimeout(ctx, time.Duration(reqWait)*time.Second+sessionDialTimeout)
		done := make(chan pollReply, 1)
		go func() {
			status, headers, body, ok := postBoundedJSON(pollCtx, &client, endpoint, l.gateway.token, struct {
				sessionBeat
				WaitSeconds int64 `json:"wait_seconds"`
			}{beat, reqWait}, sessionStateLimit)
			done <- pollReply{status, headers, body, ok}
		}()
		var reply pollReply
		preempted := false
	waiting:
		for {
			var syncCh <-chan syncHeartbeatReq
			if !syncing && !preempted {
				syncCh = l.syncReq
			}
			select {
			case reply = <-done:
				break waiting
			case <-ctx.Done():
				cancel()
				failSync(gatewayUnavailable)
				return linkStep{kind: stepStopped}
			case <-syncDeadline:
				cancel()
				return linkStep{kind: stepRetry}
			case req := <-syncCh:
				pendingSync = &req
				syncDeadline = req.ctx.Done()
				preempted = true
				cancel()
			case <-l.kick:
				if !syncing {
					if next, ok := l.beat(); !ok || !reflect.DeepEqual(next, beat) {
						preempted = true
						cancel()
					}
				}
			}
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			failSync(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		case preempted && reply.status == 0:
			continue
		case reply.status != http.StatusOK:
			step := l.refused(reply.status, reply.headers, reply.body)
			failSync(pollRefusedFault(reply.status, step))
			return step
		}
		var state sessionState
		if !reply.ok || json.Unmarshal(reply.body, &state) != nil || state.Session.WakeReason == "replaced" {
			failSync(gatewayUnavailable)
			return linkStep{kind: stepRetry}
		}
		if syncing {
			l.confirm(*pendingSync, state)
			pendingSync = nil
		} else {
			l.deliver(state)
		}
		if pendingSync == nil {
			// A cancellation or lease mismatch makes every poll answer at once, so
			// pace those at the heartbeat interval instead of spinning.
			gap := l.tuning.minPollGap
			if !syncing && unsettled(beat.Leases, state.Assignments) {
				gap = max(gap, l.interval)
			}
			if rem := gap - time.Since(started); rem > 0 {
				timer := time.NewTimer(rem)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-l.kick: // the next poll reads the heartbeat content afresh
					timer.Stop()
				case req := <-l.syncReq:
					timer.Stop()
					pendingSync = &req
				case <-timer.C:
				}
			}
		}
	}
	failSync(gatewayUnavailable)
	return linkStep{kind: stepStopped}
}

func pollRefusedFault(status int, step linkStep) fault {
	switch step.kind {
	case stepRejected:
		return unauthenticated
	case stepSuperseded:
		return sessionSuperseded
	}
	if status == http.StatusBadRequest {
		return invalidRequest
	}
	return gatewayUnavailable
}

func (l *sessionLink) signal() { poke(l.kick) }

func unsettled(leases []runtime.Lease, assignments []assignment) bool {
	return len(leases) != len(assignments) || slices.ContainsFunc(assignments, func(a assignment) bool {
		return a.CancelRequested || !slices.Contains(leases, a.Lease)
	})
}

// ---- Gateway endpoints ----

type sessionOpened struct {
	SessionID  string `json:"session_id"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	Interval    int64 `json:"heartbeat_interval_seconds"`
	PollWaitMax int64 `json:"poll_wait_max_seconds"`
}

// validSession keeps the credential on this node's own session routes.
func (g gatewayClient) validSession(s sessionOpened) bool {
	root := "/v1" + g.nodePath + "/sessions/" + url.PathEscape(s.SessionID)
	return identifier.MatchString(s.SessionID) && s.Transports.WebSocket == root+"/stream" &&
		s.Transports.LongPoll == root+"/poll" && validHeartbeatInterval(s.Interval) && s.Interval <= 3600
}
