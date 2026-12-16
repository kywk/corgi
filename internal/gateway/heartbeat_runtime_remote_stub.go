package gateway

// Remote sync health records capability discovery only. Without a dedicated
// heartbeat we have no evidence of current availability or spare capacity.
func (op *operation) remoteRuntimeEvidence(p Project, agentID string) (runtimeEvidence, error) {
	return runtimeEvidence{online: "unknown"}, nil
}
