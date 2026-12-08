package gateway

import (
	"context"
	"io"
	"net/http"

	"github.com/whippet/corgi/internal/modelmeter"
)

type rudyModelResponse struct {
	body    []byte
	status  int
	reason  string
	notSent bool
}

// invokeRudyModel keeps the HTTP diagnostics for Rudy's platform calls and
// uses the same Manager transports and delivery classification as node calls.
func (g *Gateway) invokeRudyModel(ctx context.Context, dispatch *modelDispatch) rudyModelResponse {
	ctx, cancel := context.WithTimeout(ctx, min(g.callTimeout(), rudyVerificationTimeout))
	defer cancel()
	if dispatch.providerKind == providerManager {
		body, observed := g.invokeModel(ctx, dispatch)
		if observed.Status == modelSucceeded {
			if len(body) > requestLimit {
				return rudyModelResponse{reason: "provider_response_invalid"}
			}
			return rudyModelResponse{body: body, status: http.StatusOK}
		}
		result := rudyModelResponse{reason: "provider_request_failed", notSent: observed.Status == modelNotSent}
		if ctx.Err() == context.DeadlineExceeded {
			result.reason = "provider_timeout"
		} else if result.notSent {
			result.reason = "provider_unavailable"
		}
		return result
	}
	resp, fault := modelmeter.PostProvider(ctx, g.modelHTTP, dispatch.endpoint, dispatch.credential, dispatch.body)
	if fault != "" {
		result := rudyModelResponse{reason: fault, notSent: modelmeter.BeforeSend(fault)}
		if ctx.Err() == context.DeadlineExceeded {
			result.reason = "provider_timeout"
		}
		return result
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, requestLimit+1))
	if ctx.Err() == context.DeadlineExceeded {
		return rudyModelResponse{reason: "provider_timeout"}
	}
	if err != nil || len(body) > requestLimit {
		return rudyModelResponse{reason: "provider_response_invalid"}
	}
	return rudyModelResponse{body: body, status: resp.StatusCode}
}
