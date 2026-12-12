package gateway

import (
	"context"
	"encoding/json"
	"math"
	"mime"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/whippet/corgi/internal/artifact"
)

type artifactBinding struct {
	owner    artifact.Owner
	alias    string
	contract PublicationContract
}

// Only immutable publication revisions determine the schema and retention.
// During completion the caller holds the task lock or rechecks the attempt
// before Attach. During delivery require a live receipt for this exact artifact.
func loadArtifactBinding(ctx context.Context, q rowQuerier, ref artifact.Ref, writing bool) (artifactBinding, error) {
	var b artifactBinding
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT t.workspace_id,t.project_id,t.consumer_id,t.principal_id,p.alias,
 to_jsonb(c)-'workspace_id'-'project_id'
 FROM gateway_tasks t
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (t.workspace_id,t.project_id,t.publication_id,t.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE t.id=$1 AND p.enabled AND t.payload_purged_at IS NULL
 AND NOT `+taskResourcePolicyEmergency+` AND NOT `+taskPinnedResourceRevoked+`
 AND CASE WHEN $2 THEN t.status='running' AND t.cancel_requested_at IS NULL
 ELSE t.status='succeeded' AND EXISTS (SELECT FROM gateway_artifacts a
 WHERE a.task_id=t.id AND a.artifact_id=$3 AND a.purged_at IS NULL
 AND (a.expires_at IS NULL OR a.expires_at>clock_timestamp())
 AND a.retention=CASE c.retention->>'mode' WHEN 'metadata_only' THEN 'metadata' ELSE c.retention->>'mode' END)
 END`, ref.Task, writing, ref.Artifact).Scan(&b.owner.Workspace, &b.owner.Project, &b.owner.Consumer, &b.owner.Principal, &b.alias, &raw)
	if err != nil {
		return b, err
	}
	if json.Unmarshal(raw, &b.contract) != nil || !b.contract.valid() {
		return b, artifact.ErrInvalid
	}
	return b, nil
}

func artifactPolicy(c PublicationContract) (artifact.Policy, error) {
	var mode string
	if json.Unmarshal(c.Retention["mode"], &mode) != nil {
		return artifact.Policy{}, artifact.ErrInvalid
	}
	switch mode {
	case "metadata_only":
		return artifact.Policy{Retention: "metadata"}, nil
	case "timed":
		var seconds int64
		if json.Unmarshal(c.Retention["seconds"], &seconds) != nil || seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
			return artifact.Policy{}, artifact.ErrInvalid
		}
		return artifact.Policy{Retention: "timed", TTL: time.Duration(seconds) * time.Second}, nil
	case "persistent":
		// Reviewed publication approval is necessary. Store also enforces the platform switch.
		return artifact.Policy{Retention: "persistent", PersistentApproved: true}, nil
	}
	return artifact.Policy{}, artifact.ErrInvalid
}

// Structured data is always checked against output_schema. Additional parts
// require explicit MIME types by kind in semantics.artifact_media_types,
// e.g. {"text":["text/plain"],"file":["application/pdf"]}.
func artifactMediaAllowed(c PublicationContract, kind, media string) bool {
	base, _, err := mime.ParseMediaType(media)
	if err != nil {
		return false
	}
	switch kind {
	case "data":
		return base == "application/json"
	case "text", "file":
		var types map[string][]string
		return json.Unmarshal(c.Semantics["artifact_media_types"], &types) == nil && slices.Contains(types[kind], base)
	}
	return false
}

type artifactValidation struct {
	ref      artifact.Ref
	contract PublicationContract
}
type artifactValidationKey struct{}

func validateArtifact(ctx context.Context, ref artifact.Ref, parts []artifact.Part) (string, error) {
	pin, ok := ctx.Value(artifactValidationKey{}).(artifactValidation)
	if !ok || pin.ref != ref || !validID(ref.Artifact) || len(parts) == 0 {
		return "", artifact.ErrInvalid
	}
	var schema jsonschema.Schema
	if json.Unmarshal(pin.contract.Output, &schema) != nil {
		return "", artifact.ErrInvalid
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return "", artifact.ErrInvalid
	}
	for _, p := range parts {
		if !artifactMediaAllowed(pin.contract, p.Kind, p.MediaType) || p.Kind == "data" && artifact.ValidateJSON(resolved, p.Body) != nil {
			return "", artifact.ErrInvalid
		}
	}
	return textSHA256(string(pin.contract.json())), nil
}

// Use g.db for staging before the terminal transaction. Only inline data may
// use op.tx, so storage I/O never occurs while holding the task lock.
func (g *Gateway) prepareArtifact(ctx context.Context, q rowQuerier, ref artifact.Ref, parts []artifact.Part) (*artifact.Prepared, error) {
	if g.artifacts == nil {
		return nil, artifact.ErrDenied
	}
	b, err := loadArtifactBinding(ctx, q, ref, true)
	if err != nil {
		return nil, err
	}
	policy, err := artifactPolicy(b.contract)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, artifactValidationKey{}, artifactValidation{ref, b.contract})
	return g.artifacts.Prepare(ctx, ref, parts, policy)
}

// Before deliveryInput, use deliveryInput(verified || managed) for a
// successful published task. This keeps the output in the finish hash and
// rejects worker-supplied result references, including during replay.
func (op *operation) managedArtifactTask(taskID string) (bool, error) {
	var managed bool
	err := op.row(`SELECT publication_id IS NOT NULL FROM gateway_tasks WHERE id=$1`, taskID).Scan(&managed)
	return managed, err
}

// Call from finishAttempt after lease and policy checks, before recording the
// successful finish_response. For verified results pass publishVerifiedTaskResult's
// ref and no raw input. Clear body.ResultRef on success. Roll back on any error.
func (op *operation) attachManagedArtifact(a attemptState, t taskState, verifiedRef string, output []byte) error {
	if t.Attempt == nil || t.Attempt.ID != a.ID || t.ID != a.TaskID || t.Attempt.LeaseVersion != a.LeaseVersion || a.ReclaimedAt != nil || t.Status != "running" {
		return errStale
	}
	if wantsVerifiedResult(taskDeliveryPolicy(t)) {
		if verifiedRef == "" || len(output) != 0 {
			return errResourcePolicyResultMismatch
		}
		var digest string
		err := op.row(`SELECT output,output_sha256 FROM gateway_agent_resource_verified_results
 WHERE task_id=$1 AND attempt_id=$2 AND lease_version=$3 AND result_ref=$4 AND policy_snapshot_digest=$5 FOR UPDATE`,
			t.ID, a.ID, a.LeaseVersion, verifiedRef, taskDeliveryPolicy(t).PolicySnapshotDigest).Scan(&output, &digest)
		if err != nil {
			return err
		}
		if textSHA256(string(output)) != digest {
			return errResourcePolicyResultMismatch
		}
	} else if verifiedRef != "" {
		return errResourcePolicyResultMismatch
	}
	prepared, err := op.gateway.prepareArtifact(op.ctx, op.tx, artifact.Ref{Task: t.ID, Artifact: "answer"}, []artifact.Part{{Kind: "data", MediaType: "application/json", Body: output}})
	if err != nil {
		return err
	}
	if err = prepared.Attach(op.ctx, op.tx); err != nil {
		return err
	}
	if verifiedRef != "" {
		_, err = op.exec(`UPDATE gateway_agent_resource_verified_results SET result_ref=NULL,output=NULL WHERE attempt_id=$1`, a.ID)
	}
	return err
}
