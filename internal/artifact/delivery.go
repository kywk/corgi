package artifact

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"time"
)

type Output struct {
	Info
	Body []byte
	URL  string
}

type Result struct {
	Ref
	Parts []Output
}

type record struct {
	ref            Ref
	contract, mode string
	expiry         sql.NullTime
	parts          []preparedPart
}

func (s *Store) load(ctx context.Context, o Owner, r Ref) ([]*record, error) {
	if o.Workspace == "" || o.Project == "" || o.Consumer == "" || o.Principal == "" {
		return nil, ErrDenied
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.artifact_id,a.contract_digest,a.retention,a.expires_at,p.part_no,p.kind,p.media_type,
	     p.sha256,p.byte_count,p.inline_body,coalesce(p.object_id,''),coalesce(b.backend,'')
	     FROM gateway_tasks t JOIN gateway_artifacts a ON t.id=a.task_id
	     JOIN gateway_artifact_parts p ON p.task_id=a.task_id AND p.artifact_id=a.artifact_id
	     LEFT JOIN gateway_artifact_objects b ON b.id=p.object_id AND b.task_id=t.id
	     AND b.workspace_id=t.workspace_id AND b.project_id=t.project_id AND b.state='ready'
	     WHERE t.id=$1 AND ($2='' OR a.artifact_id=$2) AND t.workspace_id=$3 AND t.project_id=$4
	     AND t.consumer_id=$5 AND t.principal_id=$6 AND t.status='succeeded'
	     AND a.purged_at IS NULL AND (a.expires_at IS NULL OR a.expires_at>statement_timestamp())
	     ORDER BY a.artifact_id,p.part_no`, r.Task, r.Artifact, o.Workspace, o.Project, o.Consumer, o.Principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []*record
	var a *record
	left := s.cfg.MaxBytes
	for rows.Next() {
		var p preparedPart
		var n int
		var id, contract, mode string
		var expiry sql.NullTime
		if err := rows.Scan(&id, &contract, &mode, &expiry, &n, &p.Kind, &p.MediaType, &p.SHA256, &p.Size, &p.body, &p.key, &p.backend); err != nil {
			return nil, err
		}
		if a == nil || a.ref.Artifact != id {
			a = &record{ref: Ref{r.Task, id}, contract: contract, mode: mode, expiry: expiry}
			records = append(records, a)
			left = s.cfg.MaxBytes
		}
		left -= p.Size
		if n != len(a.parts) || left < 0 {
			return nil, ErrDenied
		}
		if p.key != "" {
			if s.backend(p.backend) == nil {
				return nil, ErrDenied
			}
		} else if int64(len(p.body)) != p.Size || digest(p.body) != p.SHA256 {
			return nil, ErrStorage
		}
		a.parts = append(a.parts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrDenied
	}
	for _, a := range records {
		if err := s.authorize(ctx, o, a); err != nil {
			return nil, err
		}
	}
	return records, nil
}

func (s *Store) authorize(ctx context.Context, o Owner, a *record) error {
	infos := make([]Info, len(a.parts))
	for i, p := range a.parts {
		infos[i] = p.Info
	}
	if s.cfg.Authorize(ctx, o, a.ref, a.contract, infos) != nil || ctx.Err() != nil ||
		(a.expiry.Valid && !s.now().Before(a.expiry.Time)) ||
		(a.mode == "persistent" && !s.cfg.AllowPersistent) {
		return ErrDenied
	}
	return nil
}

func (s *Store) signature(o Owner, r Ref, n int, end int64) string {
	mac := hmac.New(sha256.New, s.cfg.SigningKey)
	json.NewEncoder(mac).Encode([]any{o, r, n, end})
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Store) link(o Owner, a *record, n int) string {
	end := s.now().Add(s.cfg.LinkTTL)
	if a.expiry.Valid && a.expiry.Time.Before(end) {
		end = a.expiry.Time
	}
	exp := end.UnixMicro()
	q := url.Values{"project": {o.Project}, "task": {a.ref.Task}, "artifact": {a.ref.Artifact}, "part": {strconv.Itoa(n)},
		"expires": {strconv.FormatInt(exp, 10)}, "sig": {s.signature(o, a.ref, n, exp)}}
	return s.cfg.DownloadURL + "?" + q.Encode()
}

// Deliver assembles a complete response before invoking send. Return nil from
// send only after full transmission. Progress, history and push must never use
// this method to create persisted copies.
func (s *Store) Deliver(ctx context.Context, o Owner, task string, send func([]Result) error) error {
	if send == nil {
		return ErrInvalid
	}
	results, ack, err := s.StageDelivery(ctx, o, task)
	if err != nil {
		return err
	}
	if err = send(results); err != nil {
		return err
	}
	return ack()
}

// StageDelivery lets protocol handlers acknowledge metadata-only delivery
// after the SDK has written the response. An abandoned response expires by TTL.
func (s *Store) StageDelivery(ctx context.Context, o Owner, task string) ([]Result, func() error, error) {
	if task == "" {
		return nil, nil, ErrInvalid
	}
	records, err := s.load(ctx, o, Ref{Task: task})
	if err != nil {
		return nil, nil, err
	}
	var results []Result
	for _, a := range records {
		result := Result{Ref: a.ref}
		for i, p := range a.parts {
			out := Output{Info: p.Info, Body: p.body}
			if p.key != "" {
				out.URL = s.link(o, a, i)
			}
			result.Parts = append(result.Parts, out)
		}
		results = append(results, result)

		if a.expiry.Valid && !s.now().Before(a.expiry.Time) {
			return nil, nil, ErrDenied
		}
	}
	return results, func() error {
		var errs []error
		for _, a := range records {
			if a.mode == "metadata" {
				errs = append(errs, s.complete(context.WithoutCancel(ctx), a.ref, -1))
			}
		}
		return errors.Join(errs...)
	}, nil
}

func (s *Store) parse(o Owner, q url.Values) (Ref, int, time.Time, error) {
	r := Ref{q.Get("task"), q.Get("artifact")}
	n, e1 := strconv.Atoi(q.Get("part"))
	exp, e2 := strconv.ParseInt(q.Get("expires"), 10, 64)
	end := time.UnixMicro(exp)
	if len(q["project"]) != 1 || q.Get("project") != o.Project || r.Artifact == "" || r.Task == "" || e1 != nil || e2 != nil || n < 0 || !s.now().Before(end) || !hmac.Equal([]byte(q.Get("sig")), []byte(s.signature(o, r, n, exp))) {
		return Ref{}, 0, time.Time{}, ErrDenied
	}
	return r, n, end, nil
}

// Download handles a signed GET with an independently authenticated owner.
// The transport must disable caching and serve as an attachment. No transaction
// is held across storage reads or transmission.
func (s *Store) Download(ctx context.Context, o Owner, q url.Values, w io.Writer) error {
	ref, n, end, err := s.parse(o, q)
	if err != nil {
		return err
	}
	records, err := s.load(ctx, o, ref)
	if err != nil {
		return err
	}
	a := records[0]
	if n >= len(a.parts) || a.parts[n].key == "" {
		return ErrDenied
	}
	p := a.parts[n]
	body, err := readVerified(ctx, s.backend(p.backend), p.key, p.Info)
	if err != nil {
		return err
	}
	// Removal or revocation can race a slow object read.
	var ready bool
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_artifact_objects
	     WHERE id=$1 AND state='ready' AND (expires_at IS NULL OR expires_at>clock_timestamp()))`, p.key).Scan(&ready)
	if err != nil {
		return err
	}
	if !ready || s.authorize(ctx, o, a) != nil || !s.now().Before(end) {
		return ErrDenied
	}
	count, err := w.Write(body)
	if err != nil {
		return err
	}
	if count != len(body) {
		return io.ErrShortWrite
	}
	if a.mode == "metadata" {
		return s.complete(context.WithoutCancel(ctx), ref, n)
	}
	return nil
}
