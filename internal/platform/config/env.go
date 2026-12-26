package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// reader collects every problem, so an operator can fix them in one pass.
// Messages name the variable but never repeat its value.
type reader struct {
	lookup func(string) (string, bool)
	names  []string // Every variable this program understands.
	errs   []error
}

func (e *reader) fail(name, rule string) {
	e.errs = append(e.errs, fmt.Errorf("%s %s", name, rule))
}

func (e *reader) text(name, fallback string) string {
	e.names = append(e.names, name)
	if v, _ := e.lookup(name); v != "" {
		return v
	}
	return fallback
}

// secret prefers NAME_FILE and never falls back when that file is unusable.
func (e *reader) secret(name string) string {
	e.names = append(e.names, name, name+"_FILE")
	path, set := e.lookup(name + "_FILE")
	if !set {
		v, _ := e.lookup(name)
		return v
	}
	v, err := readSecret(name, path)
	if err != nil {
		e.errs = append(e.errs, err)
	}
	return v
}

func readSecret(name, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", name, err)
	}
	value := strings.TrimRight(string(b), "\r\n")
	if value == "" {
		return "", fmt.Errorf("%s_FILE is empty", name)
	}
	return value, nil
}

// list accepts commas and whitespace as separators.
func (e *reader) list(name string) []string {
	return strings.FieldsFunc(e.text(name, ""), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

var workspaceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func (e *reader) workspaceTimezones() map[string]string {
	const name = "GATEWAY_WORKSPACE_TIMEZONES"
	entries := e.list(name)
	zones := make(map[string]string, len(entries))
	for _, entry := range entries {
		id, zone, ok := strings.Cut(entry, "=")
		if !ok || !workspaceID.MatchString(id) || zones[id] != "" || zone == "" || zone == "Local" {
			e.fail(name, "requires unique workspaceId=IANA/Zone entries")
			return nil
		}
		if _, err := time.LoadLocation(zone); err != nil {
			e.fail(name, "requires valid IANA time zones")
			return nil
		}
		zones[id] = zone
	}
	return zones
}

// WorkspaceTimezone also supplies the default for platform-wide reports.
func (c Config) WorkspaceTimezone(workspaceID string) string {
	if zone := c.WorkspaceTimezones[workspaceID]; zone != "" {
		return zone
	}
	return "Asia/Taipei"
}

// networks accepts CIDR ranges and single addresses.
func (e *reader) networks(name string) []netip.Prefix {
	var out []netip.Prefix
	for _, item := range e.list(name) {
		network, err := netip.ParsePrefix(item)
		if addr, single := netip.ParseAddr(item); single == nil {
			network, err = addr.Prefix(addr.BitLen())
		}
		if err != nil {
			e.fail(name, "must list IP addresses or CIDR ranges")
			return nil
		}
		out = append(out, network.Masked())
	}
	return out
}

func (e *reader) flag(name string) bool {
	raw := e.text(name, "false")
	v, err := strconv.ParseBool(raw)
	if err != nil {
		e.fail(name, "must be true or false")
	}
	return v
}

func (e *reader) integer(name string, fallback, low, high int) int {
	raw := e.text(name, "")
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < low || v > high {
		e.fail(name, fmt.Sprintf("must be a whole number from %d to %d", low, high))
		return fallback
	}
	return v
}

func (e *reader) duration(name string, fallback, low, high time.Duration) time.Duration {
	raw := e.text(name, "")
	if raw == "" {
		return fallback
	}
	v, err := time.ParseDuration(raw)
	if err != nil || v < low || v > high {
		e.fail(name, fmt.Sprintf("must be a duration from %s to %s, such as %s", low, high, fallback))
		return fallback
	}
	return v
}

func (e *reader) err() error { return errors.Join(e.errs...) }

// Variables lists every environment variable the Gateway reads.
func Variables() []string {
	e := &reader{lookup: func(string) (string, bool) { return "", false }}
	_ = load(e)
	slices.Sort(e.names)
	return slices.Compact(e.names)
}

// Unknown returns GATEWAY_ variables that nothing reads, which are usually
// misspelled. GATEWAY_TEST_ belongs to the test suite.
func Unknown(environ []string) []string {
	known, out := Variables(), []string{}
	for _, item := range environ {
		name, _, _ := strings.Cut(item, "=")
		if !strings.HasPrefix(name, "GATEWAY_") || strings.HasPrefix(name, "GATEWAY_TEST_") {
			continue
		}
		if _, found := slices.BinarySearch(known, name); !found {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
