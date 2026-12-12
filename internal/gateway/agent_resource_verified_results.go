package gateway

import (
	"bytes"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const gatewayResultPrefix = "gateway-result:"

var errResourcePolicyResultMismatch = &apiError{409, "resource_policy_result_mismatch", "Gateway result or step evidence does not match the delivery"}

type verifiedTaskResult struct {
	ResultRef    string `json:"result_ref"`
	Output       string `json:"output"`
	OutputSHA256 string `json:"output_sha256"`
}

type resourceStepEvidence struct {
	TaskID               string `json:"task_id"`
	AttemptID            string `json:"attempt_id"`
	LeaseVersion         int64  `json:"lease_version"`
	PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	agentresources.PolicyStep
	InputSHA256  string    `json:"input_sha256"`
	OutputSHA256 string    `json:"output_sha256"`
	VerifiedAt   time.Time `json:"verified_at"`
	ordinal      int
}

func taskDeliveryPolicy(t taskState) *agentresources.PolicySnapshot {
	if t.AgentSnapshot == nil {
		return nil
	}
	return t.AgentSnapshot.ResourcePolicy
}

func wantsVerifiedResult(policy *agentresources.PolicySnapshot) bool {
	return policy != nil && (policy.Resolution.ResultMode == agentresources.GatewayVerified || len(policy.Resolution.RequiredSteps) != 0)
}

type pinnedRedactionStep struct {
	agentresources.PolicyStep
	profile redactionProfile
}

func (op *operation) deliverySteps(t taskState) ([]pinnedRedactionStep, error) {
	policy := taskDeliveryPolicy(t)
	if !wantsVerifiedResult(policy) || policy.PolicyFormatVersion != agentresources.PolicyVersion || !policy.RequiresV2() ||
		policy.Resolution.ResultMode != agentresources.GatewayVerified || !ownsDeliveryPolicy(t, policy) ||
		len(policy.Resolution.RequiredSteps) < 1 || len(policy.Resolution.RequiredSteps) > 64 {
		return nil, errResourcePolicyResultMismatch
	}
	digest, err := policy.Hash()
	if err != nil || digest != policy.PolicySnapshotDigest {
		return nil, errResourcePolicyResultMismatch
	}
	steps := make([]pinnedRedactionStep, 0, len(policy.Resolution.RequiredSteps))
	for _, step := range policy.Resolution.RequiredSteps {
		if step.StepType != redactLiteralsStep || step.ContractRevision != 1 || !validID(step.StepID) ||
			!validID(step.ResourceID) || step.PolicyRevision < 1 || !agentResourceDigestPattern.MatchString(step.ProfileSHA256) {
			return nil, errResourcePolicyStepFailed
		}
		profile, err := op.approvedRedactionProfile(Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}, step.ProfileID, step.ProfileRevision)
		if err != nil {
			return nil, err
		}
		if profile.digest != step.ProfileSHA256 {
			return nil, errResourcePolicyStepFailed
		}
		steps = append(steps, pinnedRedactionStep{PolicyStep: step, profile: profile})
	}
	return steps, nil
}

func ownsDeliveryPolicy(t taskState, policy *agentresources.PolicySnapshot) bool {
	return t.ProjectID == policy.ProjectID && t.WorkspaceID == policy.WorkspaceID &&
		t.AgentID == policy.AgentID && t.Capability == policy.Capability
}

func (op *operation) publishVerifiedTaskResult(a attemptState, t taskState, input string) (string, error) {
	steps, err := op.deliverySteps(t)
	if err != nil {
		return "", err
	}
	digest := taskDeliveryPolicy(t).PolicySnapshotDigest
	evidence := make([]resourceStepEvidence, 0, len(steps))
	for i, step := range steps {
		output, err := step.profile.redact(input)
		if err != nil {
			return "", err
		}
		verified, err := step.profile.redact(input)
		if err != nil || verified != output {
			return "", errResourcePolicyStepFailed
		}
		evidence = append(evidence, resourceStepEvidence{
			TaskID: t.ID, AttemptID: a.ID, LeaseVersion: a.LeaseVersion, PolicySnapshotDigest: digest,
			PolicyStep: step.PolicyStep, InputSHA256: textSHA256(input), OutputSHA256: textSHA256(output),
			VerifiedAt: op.now, ordinal: i + 1,
		})
		input = output
	}
	if !redactedByAllProfiles(input, steps) {
		return "", errResourcePolicyStepFailed
	}
	ref, err := randomID(gatewayResultPrefix)
	if err != nil {
		return "", err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_resource_verified_results
		(attempt_id,task_id,lease_version,policy_snapshot_digest,result_ref,output,output_sha256,delivered_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, a.ID, t.ID, a.LeaseVersion, digest, ref, []byte(input),
		evidence[len(evidence)-1].OutputSHA256, op.now)
	if err != nil {
		return "", err
	}
	for _, e := range evidence {
		_, err := op.exec(`INSERT INTO gateway_agent_resource_step_evidence
			(attempt_id,step_ordinal,resource_id,policy_revision,step_id,step_type,contract_revision,profile_id,
			 profile_revision,profile_sha256,input_sha256,output_sha256,verified_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, e.AttemptID, e.ordinal, e.ResourceID, e.PolicyRevision,
			e.StepID, e.StepType, e.ContractRevision, e.ProfileID, e.ProfileRevision, e.ProfileSHA256,
			e.InputSHA256, e.OutputSHA256, e.VerifiedAt)
		if err != nil {
			return "", err
		}
	}
	return ref, nil
}

func textSHA256(text string) string { return agentresources.Digest([]byte(text)) }

func redactedByAllProfiles(output string, steps []pinnedRedactionStep) bool {
	for _, step := range steps {
		if step.profile.containsLiteral(output) {
			return false
		}
	}
	return true
}

const resourceStepEvidenceSelect = `SELECT r.task_id,e.attempt_id,r.lease_version,r.policy_snapshot_digest,
	e.resource_id,e.policy_revision,e.step_id,e.step_type,e.contract_revision,e.profile_id,e.profile_revision,
	e.profile_sha256,e.input_sha256,e.output_sha256,e.verified_at,e.step_ordinal
	FROM gateway_agent_resource_step_evidence e JOIN gateway_agent_resource_verified_results r USING(attempt_id)`

func scanResourceStepEvidence(row scanner) (resourceStepEvidence, error) {
	var e resourceStepEvidence
	err := row.Scan(&e.TaskID, &e.AttemptID, &e.LeaseVersion, &e.PolicySnapshotDigest,
		&e.ResourceID, &e.PolicyRevision, &e.StepID, &e.StepType, &e.ContractRevision, &e.ProfileID, &e.ProfileRevision,
		&e.ProfileSHA256, &e.InputSHA256, &e.OutputSHA256, &e.VerifiedAt, &e.ordinal)
	asUTC(&e.VerifiedAt)
	return e, err
}

func (op *operation) checkTaskResultReference(t taskState) error {
	if t.ResultRef == "" {
		return nil
	}
	if err := op.checkTaskResourcePolicy(t); err != nil {
		return err
	}
	if wantsVerifiedResult(taskDeliveryPolicy(t)) || strings.HasPrefix(t.ResultRef, gatewayResultPrefix) {
		_, err := op.readVerifiedTaskResult(t)
		return err
	}
	return nil
}

func (op *operation) taskDeliveryPurged(t taskState) (bool, error) {
	var purged bool
	err := op.row(`SELECT payload_purged_at IS NOT NULL FROM gateway_tasks WHERE id=$1`, t.ID).Scan(&purged)
	return purged, missing(err)
}

// Read inside the same transaction as result authorization. Compare the
// actual bytes, the committed finish, and every step in the pinned order.
func (op *operation) readVerifiedTaskResult(t taskState) (verifiedTaskResult, error) {
	var result verifiedTaskResult
	policy := taskDeliveryPolicy(t)
	if t.Status != "succeeded" || t.Attempt == nil || !wantsVerifiedResult(policy) ||
		!strings.HasPrefix(t.ResultRef, gatewayResultPrefix) {
		return result, errResourcePolicyResultMismatch
	}
	var output, finishHash []byte
	var deliveredAt time.Time
	err := op.row(`SELECT r.result_ref,r.output,r.output_sha256,a.finish_hash,r.delivered_at
		FROM gateway_agent_resource_verified_results r JOIN gateway_attempts a ON a.id=r.attempt_id
		WHERE r.attempt_id=$1 AND r.task_id=$2 AND a.task_id=$2 AND r.lease_version=$3 AND a.lease_version=$3
		AND r.policy_snapshot_digest=$4 AND a.agent_resource_policy_snapshot_digest=$4 AND r.result_ref=$5
		AND a.reclaimed_at=r.delivered_at AND a.finish_response->>'status'='succeeded'
		AND a.finish_response->>'result_ref'=$5 AND r.output IS NOT NULL`, t.Attempt.ID, t.ID, t.Attempt.LeaseVersion,
		policy.PolicySnapshotDigest, t.ResultRef).Scan(&result.ResultRef, &output, &result.OutputSHA256, &finishHash, &deliveredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return result, errResourcePolicyResultMismatch
	}
	if err != nil {
		return result, err
	}
	result.Output = string(output)
	if err := op.checkVerifiedDelivery(t, finishHash, result.OutputSHA256, deliveredAt, output, false); err != nil {
		return verifiedTaskResult{}, err
	}
	return result, nil
}

// Published tasks transfer the masked bytes to answer and clear the temporary
// result in the finish transaction. Replay verifies the receipt without
// recreating either copy, even after artifact retention removes the bytes.
func (op *operation) checkVerifiedArtifactReplay(a attemptState, t taskState, saved Task) error {
	if t.Status != "succeeded" || saved.Status != t.Status || saved.ID != t.ID || saved.ResultRef != "" || t.ResultRef != "" ||
		saved.Attempt == nil || saved.Attempt.ID != a.ID || saved.Attempt.LeaseVersion != a.LeaseVersion ||
		a.resourcePolicySnapshotDigest == nil || *a.resourcePolicySnapshotDigest != taskDeliveryPolicy(t).PolicySnapshotDigest {
		return errResourcePolicyResultMismatch
	}
	var output []byte
	var digest string
	var purged bool
	err := op.row(`SELECT p.inline_body,r.output_sha256,p.purged_at IS NOT NULL
		FROM gateway_agent_resource_verified_results r
		JOIN gateway_artifacts g ON g.task_id=r.task_id AND g.artifact_id='answer'
		JOIN gateway_artifact_parts p ON p.task_id=g.task_id AND p.artifact_id=g.artifact_id
		WHERE r.attempt_id=$1 AND r.task_id=$2 AND r.lease_version=$3 AND r.policy_snapshot_digest=$4
		AND r.delivered_at=$5 AND r.result_ref IS NULL AND r.output IS NULL
		AND p.part_no=0 AND p.kind='data' AND p.media_type='application/json' AND p.sha256=r.output_sha256
		AND (g.purged_at IS NULL)=(p.purged_at IS NULL)`,
		a.ID, t.ID, a.LeaseVersion, *a.resourcePolicySnapshotDigest, *a.ReclaimedAt).Scan(&output, &digest, &purged)
	if errors.Is(err, sql.ErrNoRows) {
		return errResourcePolicyResultMismatch
	}
	if err != nil {
		return err
	}
	return op.checkVerifiedDelivery(t, a.FinishHash, digest, *a.ReclaimedAt, output, purged)
}

func (op *operation) checkVerifiedDelivery(t taskState, finishHash []byte, digest string, deliveredAt time.Time, output []byte, purged bool) error {
	if !purged && (!validRedactionText(string(output), redactionMaxBytes) || textSHA256(string(output)) != digest) {
		return errResourcePolicyResultMismatch
	}
	steps, err := op.deliverySteps(t)
	if err == errResourcePolicyStepFailed {
		return errResourcePolicyResultMismatch
	}
	if err != nil {
		return err
	}
	rows, err := op.rows(resourceStepEvidenceSelect+` WHERE e.attempt_id=$1 ORDER BY e.step_ordinal`, t.Attempt.ID)
	if err != nil {
		return err
	}
	evidence, err := collect(rows, scanResourceStepEvidence)
	if err != nil {
		return err
	}
	if !validDeliveryEvidence(t, steps, evidence, finishHash, digest, deliveredAt) || (!purged && !redactedByAllProfiles(string(output), steps)) {
		return errResourcePolicyResultMismatch
	}
	return nil
}

func validDeliveryEvidence(t taskState, steps []pinnedRedactionStep, evidence []resourceStepEvidence,
	finishHash []byte, outputSHA256 string, deliveredAt time.Time) bool {
	if len(evidence) != len(steps) || len(evidence) == 0 {
		return false
	}
	input := evidence[0].InputSHA256
	if !bytes.Equal(finishHash, verifiedFinishHash(t.Attempt.LeaseVersion, input)) {
		return false
	}
	for i, e := range evidence {
		if e.ordinal != i+1 || e.TaskID != t.ID || e.AttemptID != t.Attempt.ID || e.LeaseVersion != t.Attempt.LeaseVersion ||
			e.PolicySnapshotDigest != taskDeliveryPolicy(t).PolicySnapshotDigest || e.PolicyStep != steps[i].PolicyStep ||
			e.InputSHA256 != input || !e.VerifiedAt.Equal(deliveredAt) {
			return false
		}
		input = e.OutputSHA256
	}
	return input == outputSHA256
}
