package contracts

import "testing"

// CR00 reference clock in milliseconds. SDK implementations replay these
// traces with a fake monotonic clock, never sleeps or a live Gateway.
func TestRegistrationClock(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		period, minimum, want int
	}{
		{"realtime", 5000, 0, 30000},
		{"standard", 10000, 0, 30000},
		{"background", 30000, 0, 39000},
		{"server floor", 10000, 45000, 51000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deadline := max(30000, max(tc.period*11/10, tc.minimum)+5000+1000)
			if deadline != tc.want {
				t.Fatalf("deadline %d", deadline)
			}
			for jitter := -10; jitter <= 10; jitter++ {
				arrival := max(tc.minimum, tc.period*(100+jitter)/100) + 5000
				if arrival >= deadline {
					t.Fatalf("%d%% jitter disconnects at %d", jitter, arrival)
				}
			}
		})
	}
}

func TestRegistrationSnapshotTrace(t *testing.T) {
	// All traces start online, accepting queued work and with free capacity.
	// The validator includes the credential, scope and projection.
	for _, tc := range []struct {
		name                    string
		at, health, lastSuccess int
		queue, revoked          bool
		connection, online      string
		available, ready        bool
	}{
		{"standard failure", 10000, 30000, 0, false, false, "degraded", "online", true, true},
		{"early expiry", 12000, 12000, 10000, false, false, "connected", "unknown", false, false},
		{"last valid millisecond", 29999, 30000, 20000, false, false, "connected", "online", true, true},
		{"304 at 20s", 30000, 30000, 20000, false, false, "connected", "unknown", false, false},
		{"offline queuing", 30000, 30000, 0, true, false, "disconnected", "unknown", true, false},
		{"cache boundary", 90000, 30000, 0, true, false, "disconnected", "unknown", false, false},
		{"immediate revocation", 1000, 30000, 0, true, true, "connected", "unknown", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := "connected"
			if tc.at-tc.lastSuccess >= 30000 {
				conn = "disconnected"
			} else if tc.lastSuccess == 0 && !tc.revoked {
				conn = "degraded"
			}
			online := "unknown"
			if !tc.revoked && tc.at < min(tc.health, 30000) {
				online = "online"
			}
			available := !tc.revoked && tc.at < 90000 && (online == "online" || tc.queue)
			ready := available && online == "online"
			if conn != tc.connection || online != tc.online || available != tc.available || ready != tc.ready {
				t.Fatalf("got %s %s available=%t ready=%t", conn, online, available, ready)
			}
		})
	}
}

func TestRegistrationConditionalRead(t *testing.T) {
	// Previous snapshot belongs to generation 2, revision 7, observation 100.
	// 304 validates the existing representation only. POST never returns 304.
	for _, tc := range []struct {
		name, method                        string
		generation, revision, observed, now int
		authorized, sameTag                 bool
		want                                string
	}{
		{"unchanged", "GET", 2, 7, 100, 200, true, true, "304"},
		{"changed grant", "GET", 2, 7, 100, 200, false, true, "deny"},
		{"changed credential", "GET", 2, 7, 100, 200, true, false, "200"},
		{"new health", "GET", 2, 7, 101, 200, true, false, "200"},
		{"expired", "GET", 2, 7, 100, 30100, true, true, "200"},
		{"unsaved", "POST", 2, 7, 100, 200, true, true, "200"},
		{"late reload", "GET", 1, 8, 110, 200, true, false, "ignore"},
		{"stale revision", "GET", 2, 6, 110, 200, true, false, "ignore"},
		{"stale health", "GET", 2, 7, 99, 200, true, false, "ignore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := "200"
			switch {
			case tc.generation != 2:
				got = "ignore"
			case !tc.authorized:
				got = "deny"
			case tc.revision < 7 || tc.revision == 7 && tc.observed < 100:
				got = "ignore"
			case tc.method == "GET" && tc.sameTag && tc.now < 30100:
				got = "304"
			}
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
