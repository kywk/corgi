package main

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func (t *Transport) runWS(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	conn, resp, err := websocket.Dial(dialCtx, t.wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + t.token}},
		HTTPClient: t.httpClient,
	})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols &&
			resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			t.longPollMode.Store(true)
			t.logger.Info("websocket rejected, falling back to http long-poll", "status", resp.StatusCode)
			return nil
		}
		return t.SafeErr(err)
	}
	conn.SetReadLimit(8 << 20)
	return t.serveWS(ctx, conn)
}

func (t *Transport) serveWS(parentCtx context.Context, conn *websocket.Conn) error {
	connCtx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	outCh := make(chan outbound.Frame, 64)
	t.setWSOut(outCh)
	defer func() {
		t.setWSOut(nil)
		// Concurrent callers may still hold outCh. The writer exits on cancellation.
		cancel()
		_ = conn.CloseNow()
	}()

	errCh := make(chan error, 2)
	go func() { errCh <- t.wsWriteLoop(connCtx, conn, outCh) }()
	go func() { errCh <- t.wsReadLoop(connCtx, conn) }()

	if err := t.sendRegister(connCtx); err != nil {
		return err
	}
	t.readyOnce.Do(func() { close(t.readyCh) })

	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		t.heartbeatLoop(connCtx)
	}()

	err := <-errCh
	cancel()
	<-hbDone
	return err
}

func (t *Transport) setWSOut(ch chan outbound.Frame) {
	t.wsMu.Lock()
	t.wsOut = ch
	t.wsMu.Unlock()
}

func (t *Transport) wsWriteLoop(ctx context.Context, conn *websocket.Conn, outCh <-chan outbound.Frame) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-outCh:
			if !ok {
				return nil
			}
			b, err := json.Marshal(frame)
			if err != nil {
				continue
			}
			wCtx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
			err = conn.Write(wCtx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return t.SafeErr(err)
			}
		}
	}
}

func (t *Transport) wsReadLoop(ctx context.Context, conn *websocket.Conn) error {
	for ctx.Err() == nil {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return t.SafeErr(err)
		}
		var frame outbound.Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		t.handleIncomingFrame(ctx, frame)
	}
	return ctx.Err()
}
