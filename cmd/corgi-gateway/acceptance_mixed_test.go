package main

import (
	"testing"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

// A group of one Outbound and one Direct member. Without a connected node the
// Direct member executes, afterwards the Outbound one does.
func TestAcceptanceRecoveryMixedGroup(t *testing.T) { // B2, B3
	for name, message := range map[string]bool{"direct answers a task": false, "direct answers a message": true} {
		t.Run(name, func(t *testing.T) {
			f := newAcc(t)
			node := f.agent(`{"alias":"node","name":"node","connectionMode":"outbound","role":"worker"}`)
			f.publish("upstreamAgent", node)
			up := newAccUpstream(t)
			if message {
				up.answerWithMessage()
			}
			remote := f.direct("remote", up)
			f.group("mixed", node, remote)

			f.send("mixed", "by-direct", "")
			if up.calls() != 1 {
				t.Fatalf("the Direct member was not used: %d calls", up.calls())
			}
			w := f.connect(node, "worker")
			w.read(outbound.FrameAck)
			id := f.send("mixed", "by-outbound", "")["id"].(string)
			p, _ := w.request()
			w.complete(p, nil)
			if up.calls() != 1 || p.TaskID != id {
				t.Fatalf("the Outbound member was not used: %d calls", up.calls())
			}
			// While both are enabled the group is not local Outbound.
			for _, key := range []string{"by-direct", "by-outbound", "never-sent"} {
				f.refused(accReq{}, "mixed", key, 403)
			}
			f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, remote)
			f.found("mixed", "by-outbound", id)
			f.unknown(accReq{}, "mixed", "never-sent")
			f.refused(accReq{}, "mixed", "by-direct", 403)
		})
	}
}

func TestAcceptanceRecoveryAfterCredentialRevoked(t *testing.T) { // B1
	f := newAcc(t)
	node, w := f.outbound("node", "worker")
	done := f.pairedTask("node", "k", w)
	pending := f.send("node", "pending", "")["id"].(string)
	w.request()
	f.exec(`UPDATE scheduler_agent_credentials SET revoked_at=now() WHERE agent_id=$1`, node)
	if n := f.count(`SELECT count(*) FROM scheduler_agent_credentials WHERE agent_id=$1 AND revoked_at IS NULL`, node); n != 0 {
		t.Fatalf("%d credentials are still valid", n)
	}
	f.recoverable("node", done, "k")
	f.found("node", "pending", pending)
	f.unknown(accReq{}, "node", "never-sent")
}
