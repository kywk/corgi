package gateway

import (
	"database/sql"
	"strings"
	"time"
)

func (q *reviewRequest) startTrial() (crObject, error) {
	out, err := q.trial()
	if err != nil {
		return nil, err
	}
	return q.savedTrial(regString(out, "trialId"))
}

func (q *reviewRequest) readTrial() (crObject, error) {
	return q.savedTrial(q.request.PathValue("trialId"))
}

func (q *reviewRequest) savedTrial(id string) (crObject, error) {
	if id == "" {
		return nil, errNotFound
	}
	trials, err := q.savedTrials(id)
	if err != nil {
		return nil, err
	}
	if len(trials) != 1 {
		return nil, errNotFound
	}
	return trials[0], nil
}

// Project only the recorded verdict and version pins. Member transcripts,
// policy settings, case inputs and receipt identifiers stay in storage.
func (q *reviewRequest) savedTrials(id string) ([]crObject, error) {
	rows, err := q.rows(`SELECT id,actor_id,created_at,evidence_id,expires_at,snapshots,result
 FROM gateway_registration_trials WHERE `+regScope+` AND registration_id=$4 AND ($5='' OR id=$5)
 ORDER BY created_at DESC,id DESC`, q.regArgs(q.reg, id)...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (crObject, error) {
		var trial, actor string
		var at, expires time.Time
		var ev sql.NullString
		var snapshots, results []byte
		if err := row.Scan(&trial, &actor, &at, &ev, &expires, &snapshots, &results); err != nil {
			return nil, err
		}
		pins, err := regObject(snapshots)
		if err != nil {
			return nil, err
		}
		proofs, err := regObject(results)
		if err != nil {
			return nil, err
		}
		items := []crObject{}
		for _, i := range q.items {
			pin, ok := pins[i.id].(crObject)
			if !ok {
				continue
			}
			policy, _ := pin["policy"].(crObject)
			proof, _ := proofs[i.id].(crObject)
			passed, ok := proof["passed"].(bool)
			if !ok {
				continue
			}
			verified, missing := 0, 0
			for key, raw := range proof {
				if !strings.HasPrefix(key, "case:") {
					continue
				}
				suite, _ := raw.(crObject)
				if len(suite) == 0 {
					missing++
					continue
				}
				for _, resource := range suite {
					r, _ := resource.(crObject)
					runs, _ := r["runs"].(crObject)
					verified += len(runs)
				}
			}
			items = append(items, crObject{
				"itemId": i.id, "itemRevision": reviewNumber(pin, "itemRevision"),
				"candidateId": regString(pin, "candidateId"), "candidateRevision": reviewNumber(pin, "candidateRevision"),
				"policyRevision": reviewNumber(policy, "policyRevision"), "passed": passed,
				"verifiedCases": verified, "missingSuites": missing,
			})
		}
		out := crObject{"trialId": trial, "actorId": actor, "createdAt": at.UTC(), "status": "failed", "results": items}
		if ev.Valid {
			out["status"] = "passed"
			out["evidenceId"] = ev.String
			out["expiresAt"] = expires.UTC()
		}
		return out, nil
	})
}
