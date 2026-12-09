package gateway

import "net/url"

func (op *operation) operationsReadScope(q url.Values, gate Gate) (Scope, error) {
	return op.reportScope(q, gate)
}
