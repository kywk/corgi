package corgi

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

var errOutcomeUnknown = fmt.Errorf("connection lost after sending, outcome unknown: %w", io.ErrUnexpectedEOF)

// sendOnce stops net/http from resending a request with an Idempotency-Key
// after a reused connection drops. The transport calls GetBody to resend, so
// GetBody fails while a sent request has no response. A request that was never
// written can still move to another connection.
func sendOnce(req *http.Request) *http.Request {
	var pending atomic.Bool
	body := req.GetBody
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteHeaders:         func() { pending.Store(true) },
		GotFirstResponseByte: func() { pending.Store(false) },
	}))
	req.GetBody = func() (io.ReadCloser, error) {
		if pending.Load() {
			return nil, errOutcomeUnknown
		}
		return body()
	}
	return req
}
