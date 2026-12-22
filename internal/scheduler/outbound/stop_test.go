package outbound

import "testing"

func TestStopFrameTransport(t *testing.T) {
	if !ValidFrameType("execution.stop") || !isAllowedInboundFrame("execution.stop") {
		t.Fatal("worker cannot report exit or slot release after cancellation")
	}
}
