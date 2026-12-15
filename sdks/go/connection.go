package corgi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Options configures one Workspace credential. Zero durations select defaults.
type Options struct {
	Endpoint, APIKey  string
	Projects          []string
	HTTPClient        *http.Client
	AllowInsecureHTTP bool
	RetryPolicy       *RetryPolicy
	RefreshInterval   time.Duration
	CheckTimeout      time.Duration
	SnapshotTTL       time.Duration
	InitialBackoff    time.Duration
	MaxBackoff        time.Duration
}

var projectRef = regexp.MustCompile(`^(prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[a-z0-9][a-z0-9-]{1,61}[a-z0-9])$`)

func validRef(ref string) bool { return projectRef.MatchString(ref) && !strings.Contains(ref, "--") }
func validSegment(s string) bool {
	return s != "" && s != "." && s != ".." && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "/\\?#%")
}

// Connection owns the background checks for one API key.
type Connection struct {
	client          *Client
	opts            Options
	ctx             context.Context
	cancel          context.CancelFunc
	mu              sync.Mutex // protects all projects, including canonical ID bindings
	refs            map[string]*Project
	workspace       string
	expires         time.Time
	invalid, closed bool
	listeners       map[*listener]bool
}

type Project struct {
	c             *Connection
	ref, id       string
	canonical     *Project
	state         Status
	discover      bool
	targets       map[string]Status
	known         map[string]bool
	changed, wake chan struct{}
	cancel        context.CancelFunc
	expiry        *time.Timer
	nextExpiry    time.Time
	epoch         uint64
}

// Connect validates local settings and starts independent background checks.
// Cancel ctx or call Close when the host shuts down.
func Connect(ctx context.Context, o Options) (*Connection, error) {
	u, err := ValidateURL(o.Endpoint, o.AllowInsecureHTTP)
	if err != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.TrimSpace(o.APIKey) == "" || strings.ContainsAny(o.APIKey, " \r\n\t") || len(o.Projects) == 0 {
		return nil, errors.New("corgi: endpoint, API key and projects required")
	}
	if u.Scheme == "http" && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, errors.New("corgi: test HTTP requires a loopback endpoint")
	}
	for _, ref := range o.Projects {
		if !validRef(ref) {
			return nil, errors.New("corgi: invalid project reference")
		}
	}
	for d, seconds := range map[*time.Duration]int{&o.RefreshInterval: 30, &o.CheckTimeout: 5, &o.SnapshotTTL: 90, &o.InitialBackoff: 5, &o.MaxBackoff: 60} {
		if *d < 0 {
			return nil, errors.New("corgi: negative interval")
		}
		if *d == 0 {
			*d = time.Duration(seconds) * time.Second
		}
	}
	if o.InitialBackoff > o.MaxBackoff {
		return nil, errors.New("corgi: invalid backoff range")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := NewClient(Config{BaseURL: o.Endpoint, TokenProvider: StaticTokenProvider(o.APIKey), AllowInsecureHTTP: o.AllowInsecureHTTP, HTTPClient: o.HTTPClient, RetryPolicy: o.RetryPolicy})
	if err != nil {
		return nil, err
	}
	client.httpClient.CheckRedirect = disallowRedirect
	ctx, cancel := context.WithCancel(ctx)
	c := &Connection{client: client, ctx: ctx, cancel: cancel, opts: o, refs: map[string]*Project{}, listeners: map[*listener]bool{}}
	c.mu.Lock()
	for _, ref := range o.Projects {
		if c.refs[ref] == nil {
			c.start(ref, nil)
		}
	}
	c.mu.Unlock()
	context.AfterFunc(ctx, c.Close)
	return c, nil
}

func (c *Connection) start(ref string, p *Project) *Project {
	if p == nil {
		p = &Project{c: c, ref: ref, state: Status{State: Initializing}, known: map[string]bool{}, targets: map[string]Status{}, changed: make(chan struct{})}
		c.refs[ref] = p
	}
	ctx, cancel := context.WithCancel(c.ctx)
	p.cancel = cancel
	p.wake = make(chan struct{}, 1)
	p.transition(Status{State: Handshaking, ProjectID: p.id, Revision: p.state.Revision}, map[string]Status{})
	go p.run(ctx, p.wake)
	return p
}

// Project is local. An empty ref selects the only configured project.
func (c *Connection) Project(ref string) *Project {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ref != "" {
		return c.refs[ref]
	}
	var only *Project
	for _, p := range c.refs {
		if only != nil && only != p {
			return nil
		}
		only = p
	}
	return only
}

type Projects struct{ c *Connection }

func (c *Connection) Projects() Projects { return Projects{c} }

// Open starts an independent check. The supplied context only governs admission.
func (ps Projects) Open(ctx context.Context, ref string) (*Project, error) {
	if !validRef(ref) {
		return nil, errors.New("corgi: invalid project reference")
	}
	c := ps.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.expireKey()
	if c.closed || c.invalid || c.ctx.Err() != nil {
		return nil, errors.New("corgi: connection closed or key invalid")
	}
	p := c.refs[ref]
	if p == nil || p.state.State == Unauthorized {
		return c.start(ref, p), nil
	}
	return p, nil
}

func (c *Connection) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	c.cancel()
	for l := range c.listeners {
		l.stop()
	}
	c.listeners = nil
	for _, p := range c.refs {
		if p.state.State != Closed {
			p.stop(Closed, "closed")
		}
	}
}

func (p *Project) root() *Project {
	for p.canonical != nil {
		p = p.canonical
	}
	return p
}
func (p *Project) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
func (p *Project) stop(state State, reason string) {
	p.epoch++
	p.cancel()
	p.transition(Status{ProjectID: p.id, State: state, Reason: reason, Revision: p.state.Revision}, map[string]Status{})
}
func (c *Connection) expireKey() {
	if !c.expires.IsZero() && !time.Now().Before(c.expires) {
		c.invalidate("key_expired")
	}
}
func (c *Connection) invalidate(reason string) {
	if c.invalid || c.closed {
		return
	}
	c.invalid = true
	for _, p := range c.refs {
		if p.state.State != Unauthorized || p.state.Reason != reason {
			p.stop(Unauthorized, reason)
		}
	}
}
