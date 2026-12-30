package history

import (
	"context"
	"net/url"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	m "github.com/whippet/corgi/internal/monitoring"
)

// Project grants are pairs, never independent IN lists. Keep parent grants
// available for capacity checks but do not include them in consumer totals.
const authorized = `
WITH allowed AS (
 SELECT DISTINCT p.workspace_id,p.project_id,p.parent_project_id
 FROM unnest($1::text[],$2::text[]) AS g(w,p)
 JOIN catalog_projects p ON p.workspace_id=g.w AND (g.p='' OR g.p=p.project_id)
), selected AS (
 SELECT * FROM allowed WHERE $3='' OR project_id=$3
)
`

const cleanSQL = authorized + `
SELECT EXISTS (SELECT FROM selected)
 AND NOT EXISTS (
 SELECT FROM monitoring_rollup_dirty d JOIN selected s USING(workspace_id)
 WHERE (d.bucket >= $4 AND d.bucket < $5) OR (d.bucket >= $6 AND d.bucket < $7))`

const binsSQL = authorized + `
SELECT r.workspace_id,r.project_id,r.source_project_id,r.bucket,r.basis,r.dimensions,
 r.duration_us,r.samples,r.updated_at
FROM selected JOIN monitoring_rollups r USING(workspace_id,project_id)
WHERE r.grain='hour' AND ((r.bucket >= $7 AND r.bucket < $8) OR (r.bucket >= $9 AND r.bucket < $10))
 AND ($4='' OR r.source_project_id=$4) AND ($5='' OR r.dimensions->>'group_id'=$5)
 AND ($6='' OR r.dimensions->>'target'=$6)
 AND r.dimensions->>'external' IS NOT NULL
ORDER BY r.bucket,(r.basis='ended' AND r.dimensions->>'outcome'='success') DESC NULLS LAST`

func read(ctx context.Context, tx pgx.Tx, args []any, v url.Values, current, previous m.Window) (map[string]any, error) {
	clean, err := prepare(ctx, tx, args, current, previous)
	if err != nil || !clean {
		return nil, err
	}
	c, p, err := newPeriods(current, previous, v.Get("granularity"))
	if err != nil {
		return nil, err
	}
	updated, err := loadBins(ctx, tx, args, v.Get("groupBy"), c, p)
	if err != nil || updated.IsZero() {
		return nil, err
	}
	ok, err := resolveOrder(ctx, tx, args[:6], v.Get("groupBy"), c, p)
	if err != nil || !ok {
		return nil, err
	}
	if v.Get("target") == "" {
		if ok, err = heatCapacity(ctx, tx, args[:5], c); err != nil || !ok {
			return nil, err
		}
	}
	return response(v, c, p, updated), nil
}

// prepare reports whether both windows are fully rolled up.
func prepare(ctx context.Context, tx pgx.Tx, args []any, current, previous m.Window) (clean bool, err error) {
	// Hourly bins of a week exceed the 4 MB default, which spills the sort.
	if _, err := tx.Exec(ctx, "SET LOCAL work_mem = '64MB'"); err != nil {
		return false, err
	}
	err = tx.QueryRow(ctx, cleanSQL, args[0], args[1], args[2], current.Start, current.End, previous.Start, previous.End).Scan(&clean)
	return clean, err
}

// loadBins returns the latest rollup time, or zero when the rollups cannot
// answer the query.
func loadBins(ctx context.Context, tx pgx.Tx, args []any, by string, c, p *period) (time.Time, error) {
	rows, err := tx.Query(ctx, binsSQL, args...)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	var updated time.Time
	for rows.Next() {
		var b bin
		var written time.Time
		if err := rows.Scan(&b.workspace, &b.project, &b.source, &b.at, &b.basis, &b.dimensions, &b.duration, &b.samples, &written); err != nil {
			return time.Time{}, err
		}
		if b.samples <= 0 {
			return time.Time{}, nil
		}
		if written.After(updated) {
			updated = written
		}
		add := func(a *aggregate) { a.add(b) }
		c.each(b, by, true, add)
		p.each(b, by, true, add)
	}
	return updated, rows.Err()
}

// Restrict order-sensitive reads to the final mixed success hour of each
// summary. Earlier failures are reset, later failures are already counted.
// Hour equality can be hashed. A range join compares every attempt with every
// hour. Rollup hours are whole UTC hours because the zone is Asia/Taipei.
const orderSQL = authorized + `
SELECT a.workspace_id,a.project_id,a.source_project_id,date_trunc('hour',a.ended_at,'UTC'),t.target,t.revision,
 coalesce(t.group_id,''),a.agent_id,coalesce(a.agent_version,''),coalesce(a.skill_version,''),
 coalesce(a.harness_version,''),a.outcome
FROM selected s JOIN monitoring_attempt_facts a ON date_trunc('hour',a.ended_at,'UTC')=ANY($7::timestamptz[])
 AND a.ended_at>=(SELECT min(h) FROM unnest($7::timestamptz[]) h)
 AND a.ended_at<(SELECT max(h) FROM unnest($7::timestamptz[]) h)+interval '1 hour'
JOIN monitoring_task_facts t ON (t.workspace_id,t.project_id,t.source_project_id,t.task_id)
 =(a.workspace_id,a.project_id,a.source_project_id,a.task_id)
WHERE (a.workspace_id,a.project_id)=(s.workspace_id,s.project_id)
 AND ($4='' OR a.source_project_id=$4) AND ($5='' OR t.group_id=$5) AND ($6='' OR t.target=$6)
 AND a.outcome IN ('success','failure','execution_timeout','attributed_offline')
ORDER BY a.ended_at,a.attempt_id COLLATE "C",a.workspace_id,a.project_id,a.task_id`

func resolveOrder(ctx context.Context, tx pgx.Tx, args []any, by string, periods ...*period) (bool, error) {
	mixed, hours := mixedHours(periods)
	if len(hours) == 0 {
		return true, nil
	}
	rows, err := tx.Query(ctx, orderSQL, append(args[:6:6], hours)...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		b := bin{basis: "ended"}
		if err := rows.Scan(&b.workspace, &b.project, &b.source, &b.at, &b.Target, &b.Revision, &b.Group, &b.Agent, &b.Version, &b.Skill, &b.Harness, &b.Outcome); err != nil {
			return false, err
		}
		for _, p := range periods {
			p.each(b, by, false, func(a *aggregate) { a.replay(b) })
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	unresolved := func(a *aggregate) bool { return a.successes != 0 || a.failures != 0 }
	return !slices.ContainsFunc(mixed, unresolved), nil
}

// mixedHours finds summaries whose final success hour also has failures.
func mixedHours(periods []*period) (mixed []*aggregate, hours []time.Time) {
	seen := map[time.Time]bool{}
	for _, p := range periods {
		for a := range p.aggregates() {
			if a.failures == 0 {
				continue
			}
			mixed = append(mixed, a)
			if !seen[a.lastSuccess] {
				hours = append(hours, a.lastSuccess)
				seen[a.lastSuccess] = true
			}
		}
	}
	return mixed, hours
}
