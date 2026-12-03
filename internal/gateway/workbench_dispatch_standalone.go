//go:build !pw06_integration

package gateway

// WorkbenchTaskTarget supplies the wire key for isolated dispatch tests.
// The combined build uses PW07's WorkbenchTarget.
type WorkbenchTaskTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (t WorkbenchTaskTarget) valid() bool {
	return (t.Type == "agent" || t.Type == "group") && validID(t.ID)
}
