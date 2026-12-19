package artifact

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

// Signer binds download parameters to the independently authenticated owner.
type Signer struct {
	key      []byte
	endpoint string
	now      func() time.Time
}

func NewSigner(endpoint string, key []byte) (*Signer, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || len(key) < 32 {
		return nil, ErrInvalid
	}
	return &Signer{bytes.Clone(key), endpoint, time.Now}, nil
}

func validOwner(o Owner) bool {
	return o.Workspace != "" && o.Project != "" && o.Consumer != "" && o.Principal != ""
}

func (s Signer) signature(o Owner, r Ref, n int, end int64) string {
	mac := hmac.New(sha256.New, s.key)
	json.NewEncoder(mac).Encode([]any{o, r, n, end})
	return hex.EncodeToString(mac.Sum(nil))
}

// Sign encodes expiry as Unix microseconds, matching the stored timestamp precision.
func (s Signer) Sign(o Owner, r Ref, n int, end time.Time) (string, error) {
	if len(s.key) < 32 || !validOwner(o) || r.Task == "" || r.Artifact == "" || n < 0 || end.UnixMicro() <= s.now().UnixMicro() {
		return "", ErrInvalid
	}
	exp := end.UnixMicro()
	q := url.Values{"project": {o.Project}, "task": {r.Task}, "artifact": {r.Artifact}, "part": {strconv.Itoa(n)},
		"expires": {strconv.FormatInt(exp, 10)}, "sig": {s.signature(o, r, n, exp)}}
	return s.endpoint + "?" + q.Encode(), nil
}

func (s Signer) Verify(o Owner, q url.Values) (Ref, int, time.Time, error) {
	if len(s.key) < 32 || !validOwner(o) || len(q) != 6 {
		return Ref{}, 0, time.Time{}, ErrDenied
	}
	for _, field := range []string{"project", "task", "artifact", "part", "expires", "sig"} {
		if len(q[field]) != 1 || q.Get(field) == "" {
			return Ref{}, 0, time.Time{}, ErrDenied
		}
	}
	r := Ref{q.Get("task"), q.Get("artifact")}
	n, e1 := strconv.Atoi(q.Get("part"))
	exp, e2 := strconv.ParseInt(q.Get("expires"), 10, 64)
	end := time.UnixMicro(exp)
	if q.Get("project") != o.Project || strconv.Itoa(n) != q.Get("part") || strconv.FormatInt(exp, 10) != q.Get("expires") || e1 != nil || e2 != nil || n < 0 || !s.now().Before(end) || !hmac.Equal([]byte(q.Get("sig")), []byte(s.signature(o, r, n, exp))) {
		return Ref{}, 0, time.Time{}, ErrDenied
	}
	return r, n, end, nil
}
