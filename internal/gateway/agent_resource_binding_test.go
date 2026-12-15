package gateway

import "github.com/whippet/corgi/internal/testdb"

// Approve once per publication and reuse the pinned message for later sends.
func (f fixture) approveResourceMessage(token string, m invocationMessage, tools ...string) invocationMessage {
	f.t.Helper()
	a := f.service(token)
	pin := approvedBinding(f.t, f.app, testdb.BindingTarget{
		WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID,
		LineageID: a.keyLineageID, Alias: m.Alias, RequiredTools: tools,
	})
	m.Name = m.Alias
	m.Binding = reviewPin(pin)
	return m
}
