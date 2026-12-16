package gateway

import (
	"context"
	"encoding/base64"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const instanceOnlineWindow = 90 * time.Second

var (
	instanceUUID    = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	instanceLabel   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	instanceHeaders = map[string]*regexp.Regexp{
		"Corgi-Instance-Id":   instanceUUID,
		"Corgi-App-Name":      instanceLabel,
		"Corgi-App-Version":   instanceLabel,
		"Corgi-Sdk-Language":  regexp.MustCompile(`^(go|java|node)$`),
		"Corgi-Sdk-Version":   instanceLabel,
		"Corgi-Manifest-Hash": regexp.MustCompile(`^sha256:[0-9a-f]{64}$`),
	}
)

// Call only after authorization and successful availability projection (including 304).
// Actual submissions are recorded independently in gateway_task_binding_pins.
func (op *operation) observeHeartbeat() error {
	h := op.request.Header
	for name, pattern := range instanceHeaders {
		if values := h.Values(name); len(values) > 0 && (len(values) != 1 || !pattern.MatchString(values[0])) {
			return invalid("Invalid heartbeat header")
		}
	}
	id := h.Get("Corgi-Instance-Id")
	if id == "" {
		return nil
	}
	ttl := op.gateway.instanceRetention
	if ttl == 0 {
		ttl = 24 * time.Hour
	}
	_, err := op.exec(`INSERT INTO gateway_client_instances AS i
 (workspace_id,project_id,access_client_id,instance_id,app_name,app_version,sdk_language,sdk_version,manifest_hash,last_seen,expires_at)
 VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),$10,$11)
 ON CONFLICT (workspace_id,project_id,access_client_id,instance_id) DO UPDATE SET
 app_name=excluded.app_name,app_version=excluded.app_version,sdk_language=excluded.sdk_language,
 sdk_version=excluded.sdk_version,manifest_hash=excluded.manifest_hash,
 last_seen=excluded.last_seen,expires_at=excluded.expires_at
 WHERE i.last_seen<=excluded.last_seen`, op.regArgs(id, h.Get("Corgi-App-Name"), h.Get("Corgi-App-Version"), h.Get("Corgi-Sdk-Language"), h.Get("Corgi-Sdk-Version"), h.Get("Corgi-Manifest-Hash"), op.now, op.now.Add(ttl))...)
	return err
}

func (g *Gateway) startInstanceSweep(ctx context.Context) {
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := g.sweepInstances(ctx); err != nil && ctx.Err() == nil {
					log.Print("gateway: instance cleanup failed")
				}
			}
		}
	}()
}

func (g *Gateway) sweepInstances(ctx context.Context) error {
	tx, now, err := g.beginTransaction(ctx, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM gateway_client_instances WHERE expires_at<=$1`, now); err != nil {
		return err
	}
	return tx.Commit()
}

type heartbeatInstance struct {
	ID         string    `json:"instanceId"`
	Seen       time.Time `json:"lastSeen"`
	Expires    time.Time `json:"expiresAt"`
	AppName    *string   `json:"appName,omitempty"`
	AppVersion *string   `json:"appVersion,omitempty"`
	Language   *string   `json:"sdkLanguage,omitempty"`
	SDKVersion *string   `json:"sdkVersion,omitempty"`
	Hash       *string   `json:"manifestHash,omitempty"`
}

func (q *reviewRequest) instances() (crObject, error) {
	q.actor.accessClientID = q.request.PathValue("accessClient")
	params, err := url.ParseQuery(q.request.URL.RawQuery)
	if err != nil {
		return nil, invalid("Invalid query")
	}
	limit := 50
	for k, v := range params {
		if len(v) != 1 || v[0] == "" || (k != "limit" && k != "cursor") {
			return nil, invalid("Invalid query")
		}
		if k == "limit" {
			limit, err = strconv.Atoi(v[0])
			if err != nil || limit < 1 || limit > 200 {
				return nil, invalid("Invalid limit")
			}
		}
	}
	// Sign the sort position itself so a refreshed or deleted anchor cannot move the next page.
	signature := func(position string) string {
		return base64.RawURLEncoding.EncodeToString(jsonHash([]any{"instances", q.actor.sessionHash, q.scope, q.actor.accessClientID, limit, position}))
	}
	var seen *time.Time
	var after *string
	if cursor := params.Get("cursor"); cursor != "" {
		sig, pos, ok := strings.Cut(cursor, ".")
		stamp, id, _ := strings.Cut(pos, ".")
		micros, err := strconv.ParseInt(stamp, 10, 64)
		if !ok || sig != signature(pos) || err != nil || !instanceUUID.MatchString(id) {
			return nil, invalid("Invalid cursor")
		}
		t := time.UnixMicro(micros)
		seen, after = &t, &id
	}
	var online int
	err = q.row(`SELECT (SELECT count(*) FROM gateway_client_instances WHERE `+regScope+`
 AND expires_at>$4 AND last_seen>$5) FROM gateway_access_client_projects WHERE `+regScope, q.regArgs(q.now, q.now.Add(-instanceOnlineWindow))...).Scan(&online)
	if err != nil {
		return nil, missing(err)
	}
	rows, err := q.rows(`SELECT instance_id,last_seen,expires_at,app_name,app_version,sdk_language,sdk_version,manifest_hash
 FROM gateway_client_instances WHERE `+regScope+` AND expires_at>$4
 AND ($5::timestamptz IS NULL OR last_seen<$5 OR (last_seen=$5 AND instance_id>$6))
 ORDER BY last_seen DESC,instance_id LIMIT $7`, q.regArgs(q.now, seen, after, limit+1)...)
	if err != nil {
		return nil, err
	}
	items, err := collect(rows, func(row scanner) (heartbeatInstance, error) {
		var i heartbeatInstance
		err := row.Scan(&i.ID, &i.Seen, &i.Expires, &i.AppName, &i.AppVersion, &i.Language, &i.SDKVersion, &i.Hash)
		return i, err
	})
	if err != nil {
		return nil, err
	}
	out := crObject{"instances": items[:min(len(items), limit)], "onlineCount": online}
	if len(items) > limit {
		last := items[limit-1]
		pos := strconv.FormatInt(last.Seen.UnixMicro(), 10) + "." + last.ID
		out["nextCursor"] = signature(pos) + "." + pos
	}
	return out, nil
}
