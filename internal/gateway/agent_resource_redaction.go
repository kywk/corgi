package gateway

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	redactLiteralsStep = "redact_literals"
	redactionMarker    = "[REDACTED]"
	redactionMaxBytes  = 32768
)

var errResourcePolicyStepFailed = &apiError{409, "resource_policy_step_failed", "A required Gateway step failed"}

type redactionProfile struct {
	literals []string // Longest first, for matches at the same position.
	digest   string
}

func validRedactionText(text string, maxBytes int) bool {
	return len(text) <= maxBytes && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func newRedactionProfile(literals []string) (redactionProfile, bool) {
	if len(literals) < 1 || len(literals) > 64 {
		return redactionProfile{}, false
	}
	ordered := slices.Clone(literals)
	slices.Sort(ordered)
	var body strings.Builder
	body.WriteString("corgi-agent-resource-redaction-profile-v1\n")
	for i, literal := range ordered {
		if literal == "" || !validRedactionText(literal, 256) || i > 0 && ordered[i-1] == literal {
			return redactionProfile{}, false
		}
		fmt.Fprintf(&body, "%d\t%s\n", len(literal), literal)
	}
	digest := agentresources.Digest([]byte(body.String()))
	slices.SortStableFunc(ordered, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return redactionProfile{literals: ordered, digest: digest}, true
}

func (p redactionProfile) redact(input string) (string, error) {
	if !validRedactionText(input, redactionMaxBytes) {
		return "", errResourcePolicyStepFailed
	}
	pairs := make([]string, 0, 2*len(p.literals))
	for _, literal := range p.literals {
		// Skipping absent literals also bounds work on long near-matches.
		if strings.Contains(input, literal) {
			pairs = append(pairs, literal, redactionMarker)
		}
	}
	if len(pairs) == 0 {
		return input, nil
	}
	var output redactionOutput
	output.Grow(len(input))
	// Replacer scans left to right and uses argument order to break ties.
	if _, err := strings.NewReplacer(pairs...).WriteString(&output, input); err != nil {
		return "", err
	}
	return output.String(), nil
}

func (p redactionProfile) containsLiteral(output string) bool {
	return slices.ContainsFunc(p.literals, func(literal string) bool { return strings.Contains(output, literal) })
}

type redactionOutput struct{ strings.Builder }

func (out *redactionOutput) WriteString(value string) (int, error) {
	if len(value) > redactionMaxBytes-out.Len() {
		return 0, errResourcePolicyStepFailed
	}
	return out.Builder.WriteString(value)
}

func (out *redactionOutput) Write(value []byte) (int, error) {
	return out.WriteString(string(value))
}
