package workermcp

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ---- WebSocket ----

func (l *sessionLink) runSocket(ctx context.Context, opened sessionOpened) linkStep {
	client := *l.gateway.client
	client.Timeout = 0 // the dial honors its context; a client timeout would cut the stream
	dialCtx, cancelDial := context.WithTimeout(ctx, sessionDialTimeout)
	conn, resp, err := websocket.Dial(dialCtx, l.gateway.rootURL()+opened.Transports.WebSocket, &websocket.DialOptions{
		HTTPClient:   &client,
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + l.gateway.token}},
		Subprotocols: []string{sessionSubprotocol},
	})
	cancelDial()
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return linkStep{kind: stepStopped}
		case resp == nil:
			return l.broke()
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusConflict, http.StatusNotFound,
			http.StatusTooManyRequests, http.StatusServiceUnavailable:
			var body []byte
			if resp.Body != nil {
				body, _ = io.ReadAll(io.LimitReader(resp.Body, 8192))
			}
			return l.refused(resp.StatusCode, resp.Header, body)
		case http.StatusSwitchingProtocols:
			return l.broke()
		}
		// Proxies answer 400, 403, 426, 502 and the like: long polling still works.
		return linkStep{kind: stepPoll}
	}
	defer conn.CloseNow()
	conn.SetReadLimit(sessionStateLimit)

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := max(45*time.Second, 3*l.interval)
	readDone := make(chan error, 1)
	states := make(chan sessionState)
	go func() {
		for {
			readCtx, stop := context.WithTimeout(connCtx, idle)
			var state sessionState
			err := wsjson.Read(readCtx, conn, &state)
			stop()
			if err != nil {
				readDone <- err
				return
			}
			if state.Type != "state" {
				continue
			}
			select {
			case states <- state:
			case <-connCtx.Done():
				readDone <- connCtx.Err()
				return
			}
		}
	}()

	var (
		seq, syncSeq int64
		sent         sessionBeat
		received     bool
		pending      syncHeartbeatReq
		ackDeadline  <-chan struct{}
	)
	failPending := func(code fault) {
		if ackDeadline != nil {
			pending.reply <- syncHeartbeatRes{code: code}
		}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		var syncIn <-chan syncHeartbeatReq
		if ackDeadline == nil {
			syncIn = l.syncReq
		}
		kicked, syncing := false, false
		select {
		case <-ctx.Done():
			failPending(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		case <-ackDeadline:
			return l.socketClosed(ctx, pending.ctx.Err(), received)
		case state := <-states:
			received, l.breaks = true, nil
			if ackDeadline != nil && state.Ack != nil && *state.Ack == syncSeq {
				l.confirm(pending, state)
				ackDeadline = nil
				continue
			}
			l.deliver(state)
			continue
		case err := <-readDone:
			step := l.socketClosed(ctx, err, received)
			failPending(socketCloseFault(err, step))
			return step
		case pending = <-syncIn:
			if pending.ctx.Err() != nil {
				continue
			}
			syncing = true
		case <-l.kick:
			kicked = true
		case <-timer.C:
		}
		beat, ok := l.beat()
		if !ok {
			failPending(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		}
		if kicked && seq > 0 && reflect.DeepEqual(beat, sent) {
			continue
		}
		seq++
		sent = beat
		deadline := time.Now().Add(sessionWriteTimeout)
		if syncing {
			syncSeq, ackDeadline = seq, pending.ctx.Done()
			if d, ok := pending.ctx.Deadline(); ok && d.Before(deadline) {
				deadline = d
			}
		}
		writeCtx, stop := context.WithDeadline(connCtx, deadline)
		err := wsjson.Write(writeCtx, conn, struct {
			Type string `json:"type"`
			Seq  int64  `json:"seq"`
			sessionBeat
		}{"heartbeat", seq, beat})
		stop()
		if err != nil {
			// A close frame explains a failed write; give the reader a moment to see it.
			select {
			case readErr := <-readDone:
				err = readErr
			case <-time.After(200 * time.Millisecond):
			}
			step := l.socketClosed(ctx, err, received)
			failPending(socketCloseFault(err, step))
			return step
		}
		if !syncing {
			timer.Reset(max(l.interval, time.Second))
		}
	}
}

func socketCloseFault(err error, step linkStep) fault {
	switch step.kind {
	case stepRejected:
		return unauthenticated
	case stepSuperseded:
		return sessionSuperseded
	}
	if websocket.CloseStatus(err) == 4400 {
		return invalidRequest
	}
	return gatewayUnavailable
}

func (l *sessionLink) socketClosed(ctx context.Context, err error, received bool) linkStep {
	if ctx.Err() != nil {
		return linkStep{kind: stepStopped}
	}
	switch websocket.CloseStatus(err) {
	case 4001:
		return linkStep{kind: stepRejected}
	case 4009:
		return linkStep{kind: stepSuperseded}
	case 4010, 4400:
		return linkStep{kind: stepReopen}
	case 4011:
		return linkStep{kind: stepPoll}
	case websocket.StatusGoingAway, websocket.StatusTryAgainLater:
		return linkStep{kind: stepRetry}
	}
	if received {
		return linkStep{kind: stepRetry}
	}
	return l.broke()
}

// broke records an abnormal break without any state in between. Three within
// five minutes switch to long polling.
func (l *sessionLink) broke() linkStep {
	now := time.Now()
	l.breaks = slices.DeleteFunc(l.breaks, func(t time.Time) bool { return now.Sub(t) >= wsBreakWindow })
	l.breaks = append(l.breaks, now)
	if len(l.breaks) < wsBreakLimit {
		return linkStep{kind: stepRetry}
	}
	l.breaks = nil
	return linkStep{kind: stepPoll}
}
