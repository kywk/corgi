package outbound

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler"
)

const (
	wsReadLimit    = 8 << 20
	wsWriteTimeout = 10 * time.Second
)

// HandleWS upgrades an authenticated Outbound Agent WebSocket connection and multiplexes frames.
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusMethodNotAllowed})
		return
	}
	agent, err := h.Authenticate(r.Context(), r)
	if err != nil {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusUnauthorized, Detail: "invalid or expired agent token"})
		return
	}
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusInternalServerError})
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(wsReadLimit)
	h.serveWS(r.Context(), conn, agent)
}

func (h *Hub) serveWS(parentCtx context.Context, conn *websocket.Conn, agent scheduler.AgentKey) {
	sessID := rand.Text()
	sessionVal := h.instanceID + ":" + sessID
	sess := h.registerLocalSession(sessID, agent)

	connCtx, cancel := context.WithCancel(parentCtx)
	var workers sync.WaitGroup
	var writerDone sync.WaitGroup

	defer func() {
		cancel()
		workers.Wait()
		h.removeLocalSession(sessID)
		writerDone.Wait()
		_ = conn.CloseNow()
		cleanup, cCancel := context.WithTimeout(context.WithoutCancel(parentCtx), 5*time.Second)
		defer cCancel()
		_ = h.UnregisterSession(cleanup, agent, sessionVal)
	}()

	writerDone.Add(1)
	go func() {
		defer writerDone.Done()
		h.writeWSLoop(connCtx, cancel, conn, sess)
	}()

	h.readWSLoop(connCtx, conn, agent, sessionVal, sess, &workers)
}

func (h *Hub) writeWSLoop(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, sess *localSession) {
	for item := range sess.sendCh {
		b, err := json.Marshal(item.frame)
		if err != nil {
			continue
		}
		wCtx, wCancel := context.WithTimeout(ctx, wsWriteTimeout)
		err = conn.Write(wCtx, websocket.MessageText, b)
		wCancel()
		if err != nil {
			cancel()
			return
		}
		if item.ackAttemptID != "" {
			_ = h.publishAck(ctx, item.ackAttemptID)
		}
	}
}

func (h *Hub) readWSLoop(ctx context.Context, conn *websocket.Conn, agent scheduler.AgentKey, sessionVal string, sess *localSession, workers *sync.WaitGroup) {
	for ctx.Err() == nil {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if msgType != websocket.MessageText && msgType != websocket.MessageBinary {
			continue
		}
		var frame Frame
		if json.Unmarshal(data, &frame) != nil || !ValidFrameType(frame.FrameType) {
			enqueueReply(ctx, sess, errorFrame(frame.CorrelationID, "invalid_frame", "malformed frame"))
			continue
		}
		if frame.FrameType == FrameA2ARequest || frame.FrameType == FrameDispatchRoster {
			workers.Add(1)
			go func(f Frame) {
				defer workers.Done()
				reply := h.ProcessFrame(ctx, agent, sessionVal, f)
				enqueueReply(ctx, sess, reply)
			}(frame)
			continue
		}
		reply := h.ProcessFrame(ctx, agent, sessionVal, frame)
		enqueueReply(ctx, sess, reply)
	}
}

func enqueueReply(ctx context.Context, sess *localSession, frame Frame) {
	select {
	case sess.sendCh <- outboundMsg{frame: frame}:
	case <-ctx.Done():
	}
}
