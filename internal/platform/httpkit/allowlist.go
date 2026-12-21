package httpkit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// UpstreamAllowlist permits outbound connections to public IPs plus explicitly
// allowlisted CIDRs and exact hostnames. An empty allowlist matches SafeDialContext.
type UpstreamAllowlist struct {
	cidrs []netip.Prefix
	hosts map[string]struct{}
}

// ParseUpstreamAllowlist parses comma- or whitespace-separated CIDRs, IPs, and exact hostnames.
func ParseUpstreamAllowlist(raw string) (UpstreamAllowlist, error) {
	tokens := strings.Fields(strings.ReplaceAll(raw, ",", " "))
	if len(tokens) == 0 {
		return UpstreamAllowlist{}, nil
	}
	out := UpstreamAllowlist{hosts: make(map[string]struct{})}
	for _, token := range tokens {
		if err := out.addToken(token); err != nil {
			return UpstreamAllowlist{}, err
		}
	}
	return out, nil
}

func (a *UpstreamAllowlist) addToken(token string) error {
	if strings.Contains(token, "/") {
		p, err := parseCIDR(token)
		if err != nil {
			return fmt.Errorf("invalid allowlist CIDR %q: %w", token, err)
		}
		a.cidrs = append(a.cidrs, p)
		return nil
	}
	if addr, err := netip.ParseAddr(token); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("invalid allowlist IP %q", token)
		}
		u := addr.Unmap()
		a.cidrs = append(a.cidrs, netip.PrefixFrom(u, u.BitLen()))
		return nil
	}
	host, err := validateAllowlistHost(token)
	if err != nil {
		return err
	}
	a.hosts[host] = struct{}{}
	return nil
}

func parseCIDR(token string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(token)
	if err != nil {
		return netip.Prefix{}, err
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked(), nil
	}
	return p.Masked(), nil
}

func validateAllowlistHost(token string) (string, error) {
	host := normalizeHost(token)
	if host == "" || strings.HasPrefix(host, ".") || strings.ContainsAny(host, "*:/\\?#@[]") {
		return "", fmt.Errorf("invalid allowlist host %q", token)
	}
	return host, nil
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// AllowsHost reports whether rawURL's hostname or IP literal matches the allowlist.
func (a UpstreamAllowlist) AllowsHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return a.matchesCIDR(ip)
	}
	return a.matchesHost(normalizeHost(host))
}

// DialContext resolves address once and connects directly to a permitted IP,
// re-verifying the socket peer address in ControlContext to block DNS rebinding.
func (a UpstreamAllowlist) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	netLookup, ok := lookupNetwork(network)
	if !ok {
		return nil, ErrBlocked
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, fmt.Errorf("%w: invalid address", ErrBlocked)
	}
	normHost, ips, err := a.resolvePermitted(ctx, netLookup, host)
	if err != nil {
		return nil, err
	}
	return a.dialIPs(ctx, network, port, normHost, ips)
}

func lookupNetwork(network string) (string, bool) {
	switch network {
	case "tcp":
		return "ip", true
	case "tcp4":
		return "ip4", true
	case "tcp6":
		return "ip6", true
	default:
		return "", false
	}
}

func (a UpstreamAllowlist) resolvePermitted(ctx context.Context, netLookup, host string) (string, []netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !a.permits("", ip) {
			return "", nil, ErrBlocked
		}
		return "", []netip.Addr{ip.Unmap()}, nil
	}
	normHost := normalizeHost(host)
	resolved, err := net.DefaultResolver.LookupNetIP(ctx, netLookup, host)
	if err != nil {
		return "", nil, err
	}
	permitted := make([]netip.Addr, 0, len(resolved))
	for _, ip := range resolved {
		if a.permits(normHost, ip) {
			permitted = append(permitted, ip.Unmap())
		}
	}
	if len(permitted) == 0 {
		return "", nil, ErrBlocked
	}
	return normHost, permitted, nil
}

func (a UpstreamAllowlist) dialIPs(ctx context.Context, network, port, normHost string, ips []netip.Addr) (net.Conn, error) {
	d := net.Dialer{
		Timeout:        10 * time.Second,
		ControlContext: a.controlFunc(normHost),
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if errors.Is(err, ErrBlocked) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}

func (a UpstreamAllowlist) controlFunc(normHost string) func(context.Context, string, string, syscall.RawConn) error {
	return func(_ context.Context, _, addr string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(addr)
		if err != nil || !a.permits(normHost, target.Addr()) {
			return ErrBlocked
		}
		return nil
	}
}

func (a UpstreamAllowlist) permits(normHost string, ip netip.Addr) bool {
	ip = ip.Unmap()
	if !isUnicast(ip) {
		return false
	}
	if allowed(ip) || a.matchesCIDR(ip) {
		return true
	}
	return a.matchesHost(normHost)
}

func (a UpstreamAllowlist) matchesCIDR(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !isUnicast(ip) {
		return false
	}
	for _, prefix := range a.cidrs {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (a UpstreamAllowlist) matchesHost(normHost string) bool {
	if normHost == "" || len(a.hosts) == 0 {
		return false
	}
	_, ok := a.hosts[normHost]
	return ok
}

func isUnicast(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() && ip.Zone() == ""
}
