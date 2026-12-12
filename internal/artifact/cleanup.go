package artifact

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Serialize receipts for one artifact. A successful inline response accounts
// only for inline parts (-1), never for URLs included in that response.
func (s *Store) complete(ctx context.Context, r Ref, n int) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT purged_at IS NULL FROM gateway_artifacts
	     WHERE task_id=$1 AND artifact_id=$2 AND retention='metadata' FOR UPDATE`, r.Task, r.Artifact).Scan(&active)
	if err != nil || !active {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE gateway_artifact_parts SET delivered_at=clock_timestamp()
	     WHERE task_id=$1 AND artifact_id=$2 AND delivered_at IS NULL
	     AND (($3=-1 AND object_id IS NULL) OR part_no=$3)`, r.Task, r.Artifact, n)
	if err != nil {
		return err
	}
	var done bool
	err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM gateway_artifact_parts
	     WHERE task_id=$1 AND artifact_id=$2 AND delivered_at IS NULL)`, r.Task, r.Artifact).Scan(&done)
	if err != nil {
		return err
	}
	var keys []string
	if done {
		keys, err = purge(ctx, tx, r)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.remove(ctx, keys)
}

// Purge blocks subsequent reads before attempting physical deletion. Safe to
// repeat after a policy change. Failed physical deletes are retried by Sweep.
func (s *Store) Purge(ctx context.Context, r Ref) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keys, err := purge(ctx, tx, r)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.remove(ctx, keys)
}

func purge(ctx context.Context, tx *sql.Tx, r Ref) ([]string, error) {
	_, err := tx.ExecContext(ctx, `UPDATE gateway_artifacts SET purged_at=clock_timestamp()
	     WHERE task_id=$1 AND artifact_id=$2 AND purged_at IS NULL`, r.Task, r.Artifact)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE gateway_artifact_parts SET inline_body=NULL,purged_at=clock_timestamp()
	     WHERE task_id=$1 AND artifact_id=$2 AND purged_at IS NULL`, r.Task, r.Artifact)
	if err != nil {
		return nil, err
	}
	return keysFrom(tx.QueryContext(ctx, `UPDATE gateway_artifact_objects SET state='deleting',expires_at=clock_timestamp()
	     WHERE state IN ('ready','deleting') AND id IN
	     (SELECT object_id FROM gateway_artifact_parts WHERE task_id=$1 AND artifact_id=$2)
	     RETURNING id`, r.Task, r.Artifact))
}

func keysFrom(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) remove(ctx context.Context, keys []string) error {
	var errs []error
	for _, key := range keys {
		var name string
		err := s.db.QueryRowContext(ctx, `SELECT backend FROM gateway_artifact_objects WHERE id=$1 AND state='deleting'`, key).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		backend := s.backend(name)
		if backend == nil || backend.Delete(ctx, key) != nil {
			errs = append(errs, ErrStorage)
			continue
		}
		_, err = s.db.ExecContext(ctx, `UPDATE gateway_artifact_objects SET state='deleted',deleted_at=clock_timestamp()
		     WHERE id=$1 AND state='deleting'`, key)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Sweep reclaims expired artifacts, orphan uploads and interrupted deletions.
// Move attempted deletions behind older work so a broken backend cannot starve it.
func (s *Store) Sweep(ctx context.Context, limit int) error {
	if limit <= 0 {
		return ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT task_id,artifact_id FROM gateway_artifacts
	     WHERE purged_at IS NULL AND expires_at<=statement_timestamp()
	     ORDER BY expires_at,task_id,artifact_id LIMIT $1`, limit)
	if err != nil {
		return err
	}
	var refs []Ref
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.Task, &r.Artifact); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, r := range refs {
		errs = append(errs, s.Purge(ctx, r))
	}
	keys, err := keysFrom(s.db.QueryContext(ctx, `WITH due AS (
	     SELECT id FROM gateway_artifact_objects WHERE state IN ('staged','deleting')
	     AND expires_at<=statement_timestamp() ORDER BY expires_at,id LIMIT $1 FOR UPDATE SKIP LOCKED)
	     UPDATE gateway_artifact_objects b SET state='deleting',expires_at=clock_timestamp()+interval '1 minute'
	     FROM due WHERE b.id=due.id RETURNING b.id`, limit))
	if err == nil {
		err = s.remove(ctx, keys)
	}
	return errors.Join(append(errs, err)...)
}
