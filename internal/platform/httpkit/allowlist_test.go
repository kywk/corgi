package httpkit

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestParseUpstreamAllowlist(t *testing.T) {
	al, err := ParseUpstreamAllowlist("10.0.0.0/8, 192.168.1.50\nAgent.Internal. fd00::/8")
	if err != nil {
		t.Fatal(err)
	}
	if !al.AllowsHost("http://10.1.2.3:8080/a2a") {
		t.Fatal("expected 10.1.2.3 to match CIDR")
	}
	if !al.AllowsHost("http://192.168.1.50/a2a") || al.AllowsHost("http://192.168.1.51/a2a") {
		t.Fatal("unexpected single IP match behavior")
	}
	if !al.AllowsHost("http://agent.internal/card") || !al.AllowsHost("http://AGENT.INTERNAL.:9000") {
		t.Fatal("expected case-insensitive / trailing-dot exact host match")
	}
	if al.AllowsHost("http://sub.agent.internal/card") {
		t.Fatal("unexpected wildcard subdomain match")
	}
	if !al.AllowsHost("http://[fd00::1]:8080/card") {
		t.Fatal("expected IPv6 ULA CIDR match")
	}

	empty, err := ParseUpstreamAllowlist("")
	if err != nil {
		t.Fatal(err)
	}
	if empty.AllowsHost("http://127.0.0.1:8080") || empty.AllowsHost("http://localhost:8080") {
		t.Fatal("empty allowlist must not allow hosts")
	}

	for _, bad := range []string{"10.0.0.0/99", "*.internal", "http://agent.internal", "agent.internal:8080", "fe80::1%lo0"} {
		if _, err := ParseUpstreamAllowlist(bad); err == nil {
			t.Errorf("ParseUpstreamAllowlist(%q) succeeded, want error", bad)
		}
	}
}

func TestUpstreamAllowlistEmptyBlocksPrivateAndSafeDialIgnoresEnv(t *testing.T) {
	t.Setenv("GATEWAY_UPSTREAM_ALLOWLIST", "127.0.0.0/8,localhost")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	// SafeDialContext must NEVER read GATEWAY_UPSTREAM_ALLOWLIST.
	if conn, err := SafeDialContext(t.Context(), "tcp", u.Host); !errors.Is(err, ErrBlocked) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("SafeDialContext must stay strict default-deny, got err=%v", err)
	}

	empty, err := ParseUpstreamAllowlist("")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{u.Host, net.JoinHostPort("localhost", u.Port()), "10.0.0.1:80", "169.254.169.254:80", "100.64.0.1:80", "[::1]:80"} {
		conn, err := empty.DialContext(t.Context(), "tcp", target)
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("empty.DialContext(%q) = %v, want ErrBlocked", target, err)
		}
	}
}

func TestUpstreamAllowlistPermitsCIDRAndHostname(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "pong")
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	cidrList, err := ParseUpstreamAllowlist("127.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: cidrList.DialContext}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("CIDR dial failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}

	hostList, err := ParseUpstreamAllowlist("LocalHost.")
	if err != nil {
		t.Fatal(err)
	}
	hostClient := &http.Client{Transport: &http.Transport{DialContext: hostList.DialContext}}
	resp, err = hostClient.Get("http://localhost:" + u.Port())
	if err != nil {
		t.Fatalf("hostname dial failed: %v", err)
	}
	resp.Body.Close()
}

func TestUpstreamAllowlistRejectsNonTCPAndDNSRebinding(t *testing.T) {
	al, err := ParseUpstreamAllowlist("192.168.100.0/24,trusted.internal")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := al.DialContext(t.Context(), "udp", "8.8.8.8:53"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected ErrBlocked for udp, got %v", err)
	}

	// Simulate DNS rebinding in ControlContext: non-allowlisted host connecting to private/unspecified/multicast IPs.
	evilControl := al.controlFunc("rebind.evil.example")
	for _, peer := range []string{"127.0.0.1:80", "10.0.0.5:80", "172.16.0.1:80", "192.168.1.1:80", "169.254.169.254:80", "100.64.0.1:80", "0.0.0.0:80", "224.0.0.1:80", "[::1]:80", "[fe80::1]:80", "[ff02::1]:80"} {
		if err := evilControl(t.Context(), "tcp", peer, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("ControlContext(%q) for unallowed host = %v, want ErrBlocked", peer, err)
		}
	}
	if err := evilControl(t.Context(), "tcp", "8.8.8.8:443", nil); err != nil {
		t.Errorf("ControlContext for public IP failed: %v", err)
	}
	if err := evilControl(t.Context(), "tcp", "192.168.100.5:80", nil); err != nil {
		t.Errorf("ControlContext for allowlisted CIDR failed: %v", err)
	}

	// Allowlisted CIDR still rejects unspecified/multicast IPs even if prefix covers them.
	broad, err := ParseUpstreamAllowlist("0.0.0.0/0,224.0.0.0/4,trusted.internal")
	if err != nil {
		t.Fatal(err)
	}
	trustedControl := broad.controlFunc("trusted.internal")
	for _, badIP := range []string{"0.0.0.0:80", "224.0.0.1:80", "[::]:80", "[ff02::1]:80"} {
		if err := trustedControl(t.Context(), "tcp", badIP, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("ControlContext(%q) must reject unspecified/multicast, got %v", badIP, err)
		}
	}
	if err := trustedControl(t.Context(), "tcp", "127.0.0.1:80", nil); err != nil {
		t.Errorf("ControlContext for allowlisted host unicast IP failed: %v", err)
	}
	if broad.matchesCIDR(netip.MustParseAddr("0.0.0.0")) {
		t.Fatal("matchesCIDR must reject unspecified IP")
	}

	// IPv4-mapped IPv6 addresses must not bypass SSRF checks.
	empty, _ := ParseUpstreamAllowlist("")
	for _, mapped := range []string{"[::ffff:127.0.0.1]:80", "[::ffff:169.254.169.254]:80", "[::ffff:10.0.0.1]:80"} {
		if conn, err := empty.DialContext(t.Context(), "tcp", mapped); !errors.Is(err, ErrBlocked) {
			if conn != nil {
				conn.Close()
			}
			t.Errorf("empty.DialContext(%q) = %v, want ErrBlocked", mapped, err)
		}
		if conn, err := SafeDialContext(t.Context(), "tcp", mapped); !errors.Is(err, ErrBlocked) {
			if conn != nil {
				conn.Close()
			}
			t.Errorf("SafeDialContext(%q) = %v, want ErrBlocked", mapped, err)
		}
	}
	if empty.AllowsHost("http://[::ffff:127.0.0.1]:8080") {
		t.Fatal("empty allowlist must reject IPv4-mapped loopback")
	}
}
