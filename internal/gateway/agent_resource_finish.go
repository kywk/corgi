package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This field order and spelling are part of the deployed v1 replay hash.
type finishAttemptV1 struct {
	Version   int64  `json:"lease_version"`
	Status    string `json:"status"`
	Reclaimed bool   `json:"reclaimed"`
	ResultRef string `json:"result_ref"`
}

type finishAttemptRequest struct {
	finishAttemptV1
	ToolCall        json.RawMessage `json:"tool_call"`
	Output          json.RawMessage `json:"output"`
	DispatchOutcome json.RawMessage `json:"dispatch_outcome"`
	raw             json.RawMessage
}

func decodeFinishAttempt(r *http.Request) (finishAttemptRequest, error) {
	var raw json.RawMessage
	var body finishAttemptRequest
	if err := decode(r, &raw, false); err != nil {
		return body, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		return body, invalid("Invalid JSON object or fields")
	}
	body.raw = raw
	if body.ToolCall != nil {
		if body.Status != "waiting_input" || body.checkVerifiedFields() != nil {
			return body, invalid("Invalid tool call")
		}
	}
	if body.Version <= 0 || !body.Reclaimed || body.ResultRef != "" &&
		(!resultRef.MatchString(body.ResultRef) || strings.HasPrefix(body.ResultRef, gatewayResultPrefix)) {
		return body, invalid("Invalid lease version, result reference or reclamation confirmation")
	}
	if body.DispatchOutcome != nil {
		var outcome string
		if err := json.Unmarshal(body.DispatchOutcome, &outcome); err != nil || outcome != modelNotSent ||
			body.Status != "failed" || body.ResultRef != "" || body.Output != nil {
			return body, invalid("Invalid Workbench dispatch outcome")
		}
	}
	switch body.Status {
	case "succeeded", "failed", "waiting_input", "cancelled":
		return body, nil
	default:
		return body, invalid("Invalid completion status")
	}
}

func (body finishAttemptRequest) deliveryInput(verified bool) (string, []byte, error) {
	if !verified {
		if body.Output != nil {
			return "", nil, invalid("Output requires a Gateway-verified delivery")
		}
		return "", body.finishHash(), nil
	}
	if err := body.checkVerifiedFields(); err != nil {
		return "", nil, err
	}
	if body.Status != "succeeded" {
		if body.Output != nil {
			return "", nil, invalid("Only a successful completion can include output")
		}
		return "", body.finishHash(), nil
	}
	if len(body.Output) == 0 || body.Output[0] != '"' {
		return "", nil, invalid("Successful Gateway-verified delivery requires a string output")
	}
	if len(body.Output) > 6*redactionMaxBytes+2 || !validJSONStringUnicode(body.Output) {
		return "", nil, errResourcePolicyStepFailed
	}
	var output string
	if err := json.Unmarshal(body.Output, &output); err != nil || !validRedactionText(output, redactionMaxBytes) {
		return "", nil, errResourcePolicyStepFailed
	}
	return output, verifiedFinishHash(body.Version, textSHA256(output)), nil
}

func (body finishAttemptRequest) finishHash() []byte {
	if body.ToolCall != nil {
		return jsonHash([]any{body.finishAttemptV1, body.ToolCall})
	}
	if body.DispatchOutcome == nil {
		return jsonHash(body.finishAttemptV1)
	}
	return jsonHash(struct {
		finishAttemptV1
		DispatchOutcome string `json:"dispatch_outcome"`
	}{body.finishAttemptV1, modelNotSent})
}

func (body finishAttemptRequest) checkVerifiedFields() error {
	d := json.NewDecoder(bytes.NewReader(body.raw))
	if _, err := d.Token(); err != nil {
		return invalid("Invalid JSON object or fields")
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return invalid("Invalid or repeated completion field")
		}
		switch name {
		case "lease_version", "status", "reclaimed", "output", "dispatch_outcome", "tool_call":
		default:
			return invalid("Unexpected Gateway-verified completion field")
		}
		seen[name] = true
		var value json.RawMessage
		if err := d.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return invalid("Invalid completion field value")
		}
	}
	return nil
}

// encoding/json repairs invalid UTF-8 and lone UTF-16 surrogates. A candidate
// must supply valid text before that normalization can occur.
func validJSONStringUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw)-1 {
			return false
		}
		value, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		switch {
		case value >= 0xdc00 && value <= 0xdfff:
			return false
		case value >= 0xd800 && value <= 0xdbff:
			if i+6 >= len(raw)-1 || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

// Fingerprint the decoded candidate through its digest so the result reader
// can check the first step's input against the committed finish.
func verifiedFinishHash(version int64, inputSHA256 string) []byte {
	return jsonHash(struct {
		finishAttemptV1
		InputSHA256 string `json:"output_sha256"`
	}{finishAttemptV1{Version: version, Status: "succeeded", Reclaimed: true}, inputSHA256})
}

func (op *operation) replayAttemptFinish(a attemptState, t taskState, body finishAttemptRequest, hash []byte) (reply, error) {
	policy := taskDeliveryPolicy(t)
	v2 := policy != nil && policy.RequiresV2()
	receiptOnly := t.workbench && body.DispatchOutcome != nil
	if v2 && !receiptOnly && (t.Attempt == nil || t.Attempt.ID != a.ID || t.Attempt.LeaseVersion != a.LeaseVersion) {
		return reply{}, errStale
	}
	if !bytes.Equal(hash, a.FinishHash) {
		if v2 && len(a.FinishHash) != 0 {
			return reply{}, errConflict
		}
		return reply{}, errStale
	}
	var saved Task
	if err := json.Unmarshal(a.FinishReply, &saved); err != nil {
		return reply{}, err
	}
	if body.Status == "succeeded" || body.Status == "waiting_input" || saved.ResultRef != "" {
		if err := op.checkTaskResourcePolicy(t); err != nil {
			return reply{}, err
		}
		if err := op.checkFinishReplayScope(a, t, v2); err != nil {
			return reply{}, err
		}
	}
	if body.Status == "succeeded" && wantsVerifiedResult(policy) {
		if t.outputRequired {
			if err := op.checkVerifiedArtifactReplay(a, t, saved); err != nil {
				return reply{}, err
			}
		} else if purged, err := op.taskDeliveryPurged(t); err != nil {
			return reply{}, err
		} else if purged {
			if saved.ResultRef != "" || t.ResultRef != "" {
				return reply{}, errResourcePolicyResultMismatch
			}
		} else if _, err := op.readVerifiedTaskResult(t); err != nil {
			return reply{}, err
		}
	} else if strings.HasPrefix(saved.ResultRef, gatewayResultPrefix) {
		return reply{}, errResourcePolicyResultMismatch
	}
	op.event.Action = ""
	return respond(http.StatusOK, a.FinishReply), nil
}

func (op *operation) checkFinishReplayScope(a attemptState, t taskState, v2 bool) error {
	// Replaying the saved receipt is bound to the original task. A
	// transferred projection may be suspended while its workspace remains live.
	var enabled bool
	err := op.row(`SELECT w.status='active' AND (p.status='active' OR closed.epoch IS NOT NULL)
 FROM gateway_tasks t `+closedTaskEpochJoin+`
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(t.workspace_id,t.project_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id
 WHERE (t.id,t.workspace_id,t.project_id)=($1,$2,$3)`, t.ID, t.WorkspaceID, t.ProjectID).Scan(&enabled)
	if err != nil {
		return err
	}
	node, err := op.node(a.NodeID)
	if err != nil {
		return err
	}
	if !enabled || !node.Enabled || !node.allows(t.WorkspaceID, t.ProjectID) {
		return errStale
	}
	if v2 && (node.ModelRoute != a.ModelRoute ||
		t.resourceSchedulingRequirements().blocker(op.gateway, node, t.ProjectID, t.WorkspaceID) != "") {
		return errStale
	}
	return nil
}

func (op *operation) deliveryWorkspaceEnabled(projectID, workspaceID string) (bool, error) {
	var enabled bool
	err := op.row(`SELECT p.status='active' AND w.status='active'
		FROM gateway_projects p JOIN gateway_workspaces w ON w.id=p.workspace_id
		WHERE p.id=$1 AND w.id=$2`, projectID, workspaceID).Scan(&enabled)
	return enabled, missing(err)
}
