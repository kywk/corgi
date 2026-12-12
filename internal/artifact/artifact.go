// Package artifact stages validated task outputs before the task transaction.
// Only IDs and digests belong in events. Never serialize prepared data or signed
// URLs to an outbox, history, attempt response, or log.
package artifact

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalid = errors.New("invalid artifact or policy")
	ErrDenied  = errors.New("artifact unavailable")
	ErrStorage = errors.New("artifact storage failure")
)

type Owner struct{ Workspace, Project, Consumer, Principal string }

type Ref struct{ Task, Artifact string }

type Part struct {
	Kind, MediaType string // text, data (JSON), file
	Body            []byte
}

type Info struct {
	Kind, MediaType, SHA256 string
	Size                    int64
}

type Policy struct {
	Retention          string // empty defaults to metadata
	TTL                time.Duration
	PersistentApproved bool
}

// Validate must enforce the pinned business contract (including output schema)
// for the complete artifact and return its immutable contract SHA-256.
// Authorize must recheck current credentials, task ownership, target and
// delivery policy for the supplied verified identity, contract and part list.
// Both callbacks are mandatory. Returning an error fails closed.
type Config struct {
	Validate                      func(context.Context, Ref, []Part) (string, error)
	Authorize                     func(context.Context, Owner, Ref, string, []Info) error
	Local, S3                     Objects
	Backend                       string
	InlineBytes, MaxBytes         int64 // per file threshold and total per artifact
	TemporaryTTL, MaxTTL, LinkTTL time.Duration
	AllowPersistent               bool
	DownloadURL                   string // absolute HTTPS endpoint, no query
	SigningKey                    []byte
}

type Store struct {
	db  *sql.DB
	cfg Config
	now func() time.Time
}

func New(db *sql.DB, c Config) (*Store, error) {
	u, err := url.Parse(c.DownloadURL)
	if db == nil || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		c.Validate == nil || c.Authorize == nil || len(c.SigningKey) < 32 ||
		c.InlineBytes < 0 || c.MaxBytes <= 0 || c.InlineBytes > c.MaxBytes ||
		c.LinkTTL <= 0 || c.TemporaryTTL <= 0 || c.MaxTTL <= 0 {
		return nil, ErrInvalid
	}
	c.SigningKey = bytes.Clone(c.SigningKey)
	s := &Store{db, c, time.Now}
	if s.backend(c.Backend) == nil {
		return nil, ErrInvalid
	}
	return s, nil
}

func (s *Store) backend(name string) Objects {
	switch name {
	case "local":
		return s.cfg.Local
	case "s3":
		return s.cfg.S3
	}
	return nil
}

func (s *Store) expiry(p Policy) (string, *time.Time, error) {
	ttl := p.TTL
	switch p.Retention {
	case "", "metadata":
		p.Retention = "metadata"
		if ttl == 0 {
			ttl = s.cfg.MaxTTL
		}
		ttl = min(ttl, s.cfg.TemporaryTTL, s.cfg.MaxTTL)
	case "timed":
	case "persistent":
		if !s.cfg.AllowPersistent || !p.PersistentApproved || ttl != 0 {
			return "", nil, ErrInvalid
		}
		return p.Retention, nil, nil
	default:
		return "", nil, ErrInvalid
	}
	if ttl <= 0 || ttl > s.cfg.MaxTTL {
		return "", nil, ErrInvalid
	}
	end := s.now().Add(ttl).UTC().Truncate(time.Microsecond)
	return p.Retention, &end, nil
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func inspect(p Part) (Info, error) {
	media, params, err := mime.ParseMediaType(p.MediaType)
	if err != nil || !strings.Contains(media, "/") || strings.ContainsAny(p.MediaType, "\r\n\x00") {
		return Info{}, ErrInvalid
	}
	charset := params["charset"]
	switch p.Kind {
	case "text":
		if !strings.HasPrefix(media, "text/") || !utf8.Valid(p.Body) {
			return Info{}, ErrInvalid
		}
	case "data":
		if media != "application/json" || !utf8.Valid(p.Body) || !json.Valid(p.Body) {
			return Info{}, ErrInvalid
		}
	case "file":
		charset = ""
	default:
		return Info{}, ErrInvalid
	}
	if charset != "" && !strings.EqualFold(charset, "utf-8") {
		return Info{}, ErrInvalid
	}
	return Info{p.Kind, p.MediaType, digest(p.Body), int64(len(p.Body))}, nil
}

type preparedPart struct {
	Info
	body         []byte
	key, backend string
}

type Prepared struct {
	ref                 Ref
	contract, retention string
	expires             *time.Time
	parts               []preparedPart
}

// Prepare runs before opening the terminal transaction. Unattached uploads
// remain staged for Sweep, including after a rollback or process crash.
func (s *Store) Prepare(ctx context.Context, ref Ref, parts []Part, p Policy) (*Prepared, error) {
	mode, end, err := s.expiry(p)
	if err != nil || ref.Task == "" || ref.Artifact == "" || len(parts) == 0 {
		return nil, ErrInvalid
	}
	a := &Prepared{ref: ref, retention: mode, expires: end}
	left := s.cfg.MaxBytes
	for _, part := range parts {
		left -= int64(len(part.Body))
		if left < 0 {
			return nil, ErrInvalid
		}
		info, err := inspect(part)
		if err != nil {
			return nil, err
		}
		a.parts = append(a.parts, preparedPart{Info: info, body: append([]byte{}, part.Body...)})
	}
	contract, err := s.cfg.Validate(ctx, ref, parts)
	if err != nil || !digestPattern.MatchString(contract) {
		return nil, ErrInvalid
	}
	a.contract = contract
	for i := range a.parts {
		item := &a.parts[i]
		if item.Kind != "file" || item.Size <= s.cfg.InlineBytes {
			continue
		}
		var id [32]byte
		rand.Read(id[:])
		item.key = hex.EncodeToString(id[:])
		deadline := s.now().Add(min(s.cfg.TemporaryTTL, s.cfg.MaxTTL))
		if end != nil && end.Before(deadline) {
			deadline = *end
		}
		res, err := s.db.ExecContext(ctx, `INSERT INTO gateway_artifact_objects(id,task_id,workspace_id,project_id,backend,expires_at)
		     SELECT $1,id,workspace_id,project_id,$3,$4 FROM gateway_tasks WHERE id=$2`, item.key, ref.Task, s.cfg.Backend, deadline)
		if err = one(res, err); err != nil {
			return nil, err
		}
		upload, cancel := context.WithDeadline(ctx, deadline)
		err = verifyUpload(upload, s.backend(s.cfg.Backend), item.key, item.body, item.Info)
		cancel()
		if err != nil {
			return nil, err
		}
		item.body = nil
	}
	return a, nil
}

func one(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDenied
	}
	return nil
}

// Attach must run with EG06's task lock, state transition, charges and outbox.
// Roll back the entire transaction on any error.
func (a *Prepared) Attach(ctx context.Context, tx *sql.Tx) error {
	if a == nil || len(a.parts) == 0 || tx == nil {
		return ErrInvalid
	}
	t, id := a.ref.Task, a.ref.Artifact
	err := one(tx.ExecContext(ctx, `INSERT INTO gateway_artifacts(task_id,artifact_id,contract_digest,retention,expires_at)
	     SELECT $1,$2,$3,$4,$5 WHERE $5::timestamptz IS NULL OR $5>clock_timestamp()`, t, id, a.contract, a.retention, a.expires))
	if err != nil {
		return err
	}
	for i, p := range a.parts {
		var inline any = p.body
		if p.key != "" {
			inline = nil
			err = one(tx.ExecContext(ctx, `UPDATE gateway_artifact_objects SET state='ready',expires_at=$3
			     WHERE id=$1 AND task_id=$2 AND state='staged' AND expires_at>clock_timestamp()`, p.key, t, a.expires))
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO gateway_artifact_parts(task_id,artifact_id,part_no,kind,media_type,byte_count,sha256,inline_body,object_id)
		     VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''))`, t, id, i, p.Kind, p.MediaType, p.Size, p.SHA256, inline, p.key)
		if err != nil {
			return err
		}
	}
	return nil
}
