package config

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Database struct {
	URL                  string
	Schema               string // Empty keeps the role's own search_path.
	MaxConns, MinConns   int    // Zero keeps the driver default or the URL setting.
	MaxLifetime, MaxIdle time.Duration
}

type databaseParts struct{ url, host, port, name, user, password, sslMode, sslRootCert string }

func loadDatabase(e *reader) Database {
	p := databaseParts{
		url: e.secret("GATEWAY_DATABASE_URL"), host: e.text("GATEWAY_DATABASE_HOST", ""), port: e.text("GATEWAY_DATABASE_PORT", ""),
		name: e.text("GATEWAY_DATABASE_NAME", ""), user: e.text("GATEWAY_DATABASE_USER", ""), password: e.secret("GATEWAY_DATABASE_PASSWORD"),
		sslMode: e.text("GATEWAY_DATABASE_SSLMODE", ""), sslRootCert: e.text("GATEWAY_DATABASE_SSLROOTCERT", ""),
	}
	dsn, err := p.join()
	if err != nil {
		e.errs = append(e.errs, err)
	}
	return Database{
		URL: dsn, Schema: e.text("GATEWAY_DATABASE_SCHEMA", ""),
		MaxConns:    e.integer("GATEWAY_DATABASE_MAX_CONNS", 0, 1, 10_000),
		MinConns:    e.integer("GATEWAY_DATABASE_MIN_CONNS", 0, 0, 10_000),
		MaxLifetime: e.duration("GATEWAY_DATABASE_CONN_LIFETIME", 30*time.Minute, time.Minute, 24*time.Hour),
		MaxIdle:     e.duration("GATEWAY_DATABASE_CONN_IDLE_TIME", 5*time.Minute, 10*time.Second, 24*time.Hour),
	}
}

// Tune applies the pool and schema settings to a parsed URL.
func (d Database) Tune(c *pgxpool.Config) {
	c.MaxConnLifetime, c.MaxConnIdleTime = d.MaxLifetime, d.MaxIdle
	if d.MaxConns > 0 {
		c.MaxConns = int32(d.MaxConns)
	}
	if d.MinConns > 0 {
		c.MinConns = min(int32(d.MinConns), c.MaxConns)
	}
	if d.Schema != "" {
		c.ConnConfig.RuntimeParams["search_path"] = pgx.Identifier{d.Schema}.Sanitize()
	}
}

// join lets separate settings replace the matching part of the URL, so one
// deployment can change only the database name.
func (p databaseParts) join() (string, error) {
	if p == (databaseParts{url: p.url}) {
		return p.url, nil
	}
	u, err := url.Parse(p.url)
	if err != nil || (p.url != "" && u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// The parse error would repeat the URL, which may hold a password.
		return "", errors.New("GATEWAY_DATABASE_URL must start with postgres:// to be combined with other GATEWAY_DATABASE_ settings")
	}
	if p.url == "" {
		u.Scheme = "postgres"
		if p.host == "" || p.name == "" || p.user == "" {
			return "", errors.New("without GATEWAY_DATABASE_URL, set GATEWAY_DATABASE_HOST, GATEWAY_DATABASE_NAME and GATEWAY_DATABASE_USER")
		}
	}
	p.setAddress(u)
	if p.name != "" {
		u.Path = "/" + p.name
	}
	p.setUser(u)
	q := u.Query()
	for key, value := range map[string]string{"sslmode": p.sslMode, "sslrootcert": p.sslRootCert} {
		if value != "" {
			q.Set(key, value)
		}
	}
	if strings.HasPrefix(p.host, "/") { // A directory holding a Unix socket.
		q.Set("host", p.host)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (p databaseParts) setAddress(u *url.URL) {
	host, port := u.Hostname(), u.Port()
	if p.host != "" {
		host = p.host
	}
	if p.port != "" {
		port = p.port
	}
	if port == "" {
		port = "5432"
	}
	if strings.HasPrefix(host, "/") {
		host = "localhost" // The host query parameter takes precedence.
	}
	u.Host = net.JoinHostPort(host, port)
}

func (p databaseParts) setUser(u *url.URL) {
	user, password := u.User.Username(), ""
	if v, ok := u.User.Password(); ok {
		password = v
	}
	if p.user != "" {
		user = p.user
	}
	if p.password != "" {
		password = p.password
	}
	u.User = url.UserPassword(user, password)
	if password == "" {
		u.User = url.User(user)
	}
}
