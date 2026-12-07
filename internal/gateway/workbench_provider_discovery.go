package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/runtime"
)

const (
	providerDiscoveryTimeout = 10 * time.Second
	managerRefreshInterval   = 30 * time.Second
	managerAvailabilityTTL   = 90 * time.Second
)

type providerSyncJob struct {
	id, kind, endpoint string
	credential         []byte
	version, sequence  int64
}

type providerCatalog struct {
	capacity  *runtime.ManagerCapacity
	models    []string
	revision  int64
	errorCode string
}

const providerSyncFields = `p.id,p.kind,p.endpoint,p.credential,p.version,p.sync_sequence`

func scanProviderSyncJob(row scanner) (providerSyncJob, error) {
	var job providerSyncJob
	err := row.Scan(&job.id, &job.kind, &job.endpoint, &job.credential, &job.version, &job.sequence)
	return job, missing(err)
}

func (g *Gateway) syncWorkbenchProvider(r *http.Request) (reply, error) {
	var job providerSyncJob
	_, err := g.execute(r, adminSession, "provider.sync", func(op *operation) (reply, error) {
		if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
			return reply{}, err
		}
		if err := decode(r, &struct{}{}, true); err != nil {
			return reply{}, err
		}
		id := r.PathValue("provider_id")
		provider, err := op.workbenchProvider(id)
		if err != nil {
			return reply{}, err
		}
		if provider.ConnectionMode == providerOutbound {
			// An outbound Provider's catalog arrives with its session; nothing is dialed.
			return reply{}, errState
		}
		if !provider.Enabled {
			return reply{}, errPolicy
		}
		op.event.ResourceID = id
		job, err = scanProviderSyncJob(op.row(`UPDATE gateway_workbench_providers p SET
			sync_sequence=sync_sequence+1,last_sync_attempt_at=$2 WHERE id=$1 RETURNING `+providerSyncFields, id, op.now))
		return reply{}, err
	})
	if err != nil {
		return reply{}, err
	}
	result := g.discoverProvider(r.Context(), job)
	// Persist the observation for the admitted sync even if the caller disconnects.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	p, err := g.finishProviderSync(ctx, job, result)
	return respond(http.StatusOK, p), err
}

func (g *Gateway) discoverProvider(ctx context.Context, job providerSyncJob) providerCatalog {
	if len(job.credential) == 0 {
		return providerCatalog{errorCode: "provider_credential_missing"}
	}
	secret, err := g.openCredential(providerCredentialScope, job.id, job.credential)
	if err != nil {
		return providerCatalog{errorCode: "provider_credential_invalid"}
	}
	ctx, cancel := context.WithTimeout(ctx, providerDiscoveryTimeout)
	defer cancel()

	var result providerCatalog
	switch job.kind {
	case providerOpenAI:
		result = g.discoverOpenAIModels(ctx, job.endpoint, secret)
	case providerManager:
		manager := runtime.NewMCPModelProvider(job.endpoint, secret, g.modelHTTP)
		result.revision, result.models, result.capacity, err = manager.CatalogWithCapacity(ctx, job.id)
		if err != nil {
			result.errorCode = "manager_discovery_failed"
			switch {
			case errors.Is(err, runtime.ErrMCPModelProviderAuth):
				result.errorCode = "provider_authentication_failed"
			case errors.Is(err, runtime.ErrMCPModelProviderCatalog):
				result.errorCode = "provider_catalog_invalid"
			}
		}
	default:
		return providerCatalog{errorCode: "provider_catalog_invalid"}
	}
	if ctx.Err() != nil {
		return providerCatalog{errorCode: "provider_discovery_timeout"}
	}
	if result.errorCode != "" {
		return result
	}
	for _, id := range result.models {
		if !validProviderModelID(id) || echoesCredential(id, secret) {
			return providerCatalog{errorCode: "provider_catalog_invalid"}
		}
	}
	result.models = append([]string{}, result.models...)
	slices.Sort(result.models)
	result.models = slices.Compact(result.models)
	return result
}

func (g *Gateway) discoverOpenAIModels(ctx context.Context, endpoint, secret string) providerCatalog {
	var cursor string
	var models []string
	seen := make(map[string]bool)
	for page := 0; page < 32; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/models", nil)
		if err != nil {
			return providerCatalog{errorCode: "provider_catalog_invalid"}
		}
		if cursor != "" {
			query := req.URL.Query()
			query.Set("after", cursor)
			req.URL.RawQuery = query.Encode()
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := g.modelHTTP.Do(req)
		if err != nil {
			return providerCatalog{errorCode: "provider_unreachable"}
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return providerCatalog{errorCode: "provider_authentication_failed"}
			}
			return providerCatalog{errorCode: "provider_catalog_failed"}
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, requestLimit+1))
		resp.Body.Close()
		var result struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err != nil || len(raw) > requestLimit || json.Unmarshal(raw, &result) != nil || result.Data == nil ||
			len(models)+len(result.Data) > 4096 {
			return providerCatalog{errorCode: "provider_catalog_invalid"}
		}
		for _, model := range result.Data {
			models = append(models, model.ID)
		}
		if !result.HasMore {
			return providerCatalog{models: models}
		}
		if len(result.Data) == 0 {
			return providerCatalog{errorCode: "provider_catalog_invalid"}
		}
		cursor = result.LastID
		if cursor == "" {
			cursor = result.Data[len(result.Data)-1].ID
		}
		if len(cursor) > 1024 || strings.ContainsRune(cursor, 0) || seen[cursor] {
			return providerCatalog{errorCode: "provider_catalog_invalid"}
		}
		seen[cursor] = true
	}
	return providerCatalog{errorCode: "provider_catalog_invalid"}
}

func (g *Gateway) finishProviderSync(ctx context.Context, job providerSyncJob, result providerCatalog) (workbenchProvider, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return workbenchProvider{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	var version, sequence int64
	var priorRevision *int64
	if err := op.row(`SELECT version,sync_sequence,manager_revision FROM gateway_workbench_providers WHERE id=$1`, job.id).
		Scan(&version, &sequence, &priorRevision); err != nil {
		return workbenchProvider{}, missing(err)
	}
	if job.version != version || job.sequence != sequence {
		return workbenchProvider{}, errVersion
	}
	if result.errorCode == "" && job.kind == providerManager && priorRevision != nil && result.revision <= *priorRevision {
		result.errorCode, err = op.checkManagerCatalogRevision(job.id, *priorRevision, result)
		if err != nil {
			return workbenchProvider{}, err
		}
	}
	if result.errorCode == "" {
		err = op.saveProviderCatalog(job, result)
	} else {
		_, err = op.exec(`UPDATE gateway_workbench_providers SET sync_status='failed',sync_error_code=$2,
			catalog_verified=catalog_verified AND $2 NOT IN ('provider_authentication_failed','provider_credential_invalid') WHERE id=$1`,
			job.id, result.errorCode)
	}
	if err != nil {
		return workbenchProvider{}, err
	}
	if err := op.expire(); err != nil {
		return workbenchProvider{}, err
	}
	p, err := op.workbenchProvider(job.id)
	if err != nil {
		return workbenchProvider{}, err
	}
	return p, op.commit()
}

func (op *operation) checkManagerCatalogRevision(id string, priorRevision int64, result providerCatalog) (string, error) {
	if result.revision < priorRevision {
		return "manager_revision_conflict", nil
	}
	rows, err := op.rows(`SELECT model_id FROM gateway_workbench_provider_models WHERE provider_id=$1 AND present`, id)
	if err != nil {
		return "", err
	}
	previous, err := collect(rows, func(row scanner) (string, error) {
		var model string
		err := row.Scan(&model)
		return model, err
	})
	if err != nil {
		return "", err
	}
	slices.Sort(previous)
	if !slices.Equal(previous, result.models) {
		return "manager_revision_conflict", nil
	}
	return "", nil
}

func (op *operation) saveProviderCatalog(job providerSyncJob, result providerCatalog) error {
	models := pq.Array(result.models)
	if _, err := op.exec(`UPDATE gateway_workbench_provider_models SET present=false
		WHERE provider_id=$1 AND present AND NOT (model_id=ANY($2::text[]))`, job.id, models); err != nil {
		return err
	}
	if _, err := op.exec(`INSERT INTO gateway_workbench_provider_models (provider_id,model_id)
		SELECT $1,id FROM unnest($2::text[]) AS model(id)
		ON CONFLICT (provider_id,model_id) DO UPDATE SET present=true WHERE NOT gateway_workbench_provider_models.present`,
		job.id, models); err != nil {
		return err
	}
	var maxWorkers, busyWorkers *int64
	if result.capacity != nil {
		maxWorkers, busyWorkers = &result.capacity.MaxWorkers, &result.capacity.BusyWorkers
	}
	var until *time.Time
	var revision *int64
	if job.kind == providerManager {
		availableUntil := op.now.Add(managerAvailabilityTTL)
		until, revision = &availableUntil, &result.revision
	}
	_, err := op.exec(`UPDATE gateway_workbench_providers SET sync_status='succeeded',sync_error_code='',
		last_sync_success_at=$2,catalog_verified=true,manager_revision=$3,available_until=$4,max_workers=$5,busy_workers=$6 WHERE id=$1`,
		job.id, op.now, revision, until, maxWorkers, busyWorkers)
	return err
}

func (g *Gateway) refreshWorkbenchManagers(ctx context.Context) {
	defer g.background.Done()
	ticker := time.NewTicker(providerDiscoveryTimeout)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			jobs, err := g.dueManagerSyncJobs(ctx)
			if err != nil && ctx.Err() == nil {
				log.Print("gateway: could not schedule Manager discovery")
			}
			var running sync.WaitGroup
			for _, job := range jobs {
				running.Add(1)
				go func() {
					defer running.Done()
					result := g.discoverProvider(ctx, job)
					_, err := g.finishProviderSync(ctx, job, result)
					if err != nil && err != errVersion && ctx.Err() == nil {
						log.Print("gateway: could not save Manager discovery")
					}
				}()
			}
			running.Wait()
		}
	}
}

func (g *Gateway) dueManagerSyncJobs(ctx context.Context) ([]providerSyncJob, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	rows, err := op.rows(`WITH due AS (
		SELECT id FROM gateway_workbench_providers WHERE kind='mcp_manager' AND connection_mode='inbound' AND enabled AND credential IS NOT NULL
			AND (last_sync_attempt_at IS NULL OR last_sync_attempt_at<=$2)
			ORDER BY last_sync_attempt_at NULLS FIRST,id LIMIT 16
	) UPDATE gateway_workbench_providers p SET sync_sequence=p.sync_sequence+1,last_sync_attempt_at=$1
		FROM due WHERE p.id=due.id RETURNING `+providerSyncFields, now, now.Add(-managerRefreshInterval))
	if err != nil {
		return nil, err
	}
	jobs, err := collect(rows, scanProviderSyncJob)
	if err != nil {
		return nil, err
	}
	if err := op.commit(); err != nil {
		return nil, err
	}
	return jobs, nil
}
