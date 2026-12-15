package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

const agentResourceTextLimit = 32768

var (
	agentResourceSlugPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,127}$`)
	errAgentResourceArchived     = &apiError{http.StatusConflict, "resource_archived", "Agent resource is archived"}
	errAgentResourceBase         = &apiError{http.StatusConflict, "version_conflict", "Published revision changed. Reload the resource and try again."}
	errAgentResourceDraftVersion = &apiError{http.StatusConflict, "version_conflict", "Draft version changed. Reload the draft and try again."}
)

type AgentResourceSettings struct {
	Slug          string                  `json:"slug"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description"`
	ContentFormat string                  `json:"content_format"`
	TextBody      string                  `json:"text_body"`
	RequiredTools []string                `json:"required_tools"`
	Package       *agentresources.Package `json:"package,omitempty"`
}

type AgentResourceDraft struct {
	ResourceID           string                  `json:"resource_id"`
	BaseRevision         int64                   `json:"base_revision"`
	DraftVersion         int64                   `json:"draft_version"`
	Settings             AgentResourceSettings   `json:"settings"`
	TextSHA256           string                  `json:"text_sha256"`
	TextSizeBytes        int                     `json:"text_size_bytes"`
	Author               Actor                   `json:"author"`
	UpdatedAt            time.Time               `json:"updated_at"`
	ChangeReasonCode     string                  `json:"change_reason_code"`
	State                string                  `json:"state"`
	ReviewRequired       bool                    `json:"review_required"`
	RudyEvidenceRequired bool                    `json:"rudy_evidence_required,omitempty"`
	Preflight            *AgentResourcePreflight `json:"preflight,omitempty"`
	Review               *AgentResourceReview    `json:"review,omitempty"`
}

type AgentResourceProblem struct {
	Code         string                     `json:"code"`
	Field        string                     `json:"field,omitempty"`
	LimitBytes   int                        `json:"limit_bytes,omitempty"`
	ActualBytes  *int                       `json:"actual_bytes,omitempty"`
	PlatformCase *PlatformCaseMountLocation `json:"platform_case,omitempty"`
}

type agentResourceError struct {
	AgentResourceProblem
	Message string `json:"message"`
	status  int
}

func (e *agentResourceError) Error() string { return e.Code }

func (e *agentResourceError) Unwrap() error { return &apiError{e.status, e.Code, e.Message} }

func invalidAgentResourceField(field, message string) *agentResourceError {
	return &agentResourceError{AgentResourceProblem: AgentResourceProblem{Code: "invalid_request", Field: field},
		Message: message, status: http.StatusBadRequest}
}

func agentResourceContentTooLarge(field string, limit, actual int) *agentResourceError {
	return &agentResourceError{AgentResourceProblem: AgentResourceProblem{
		Code: "resource_content_too_large", Field: field, LimitBytes: limit, ActualBytes: &actual,
	}, Message: "Resource content exceeds the byte limit", status: http.StatusRequestEntityTooLarge}
}

func validateAgentResourceText(field, value string) error {
	if value == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return invalidAgentResourceField(field, "Expected non-empty UTF-8 text without NUL")
	}
	if len(value) > agentResourceTextLimit {
		return agentResourceContentTooLarge(field, agentResourceTextLimit, len(value))
	}
	return nil
}

func (s AgentResourceSettings) validate(kind string) error {
	switch {
	case !agentResourceSlugPattern.MatchString(s.Slug):
		return invalidAgentResourceField("/settings/slug", "Invalid agent resource slug")
	case !validLabel(s.Name, 256) || !utf8.ValidString(s.Name):
		return invalidAgentResourceField("/settings/name", "Invalid agent resource name")
	case len(s.Description) > 2048 || !utf8.ValidString(s.Description) || strings.ContainsRune(s.Description, 0):
		return invalidAgentResourceField("/settings/description", "Invalid agent resource description")
	case s.ContentFormat != "text/plain":
		return invalidAgentResourceField("/settings/content_format", "Expected text/plain")
	case s.RequiredTools == nil || len(s.RequiredTools) > 64:
		return invalidAgentResourceField("/settings/required_tools", "Expected an array of at most 64 tool identifiers")
	}
	tools := make(map[string]bool, len(s.RequiredTools))
	for i, tool := range s.RequiredTools {
		if !validID(tool) || tools[tool] {
			return invalidAgentResourceField("/settings/required_tools/"+strconv.Itoa(i), "Invalid or repeated tool identifier")
		}
		tools[tool] = true
	}
	if err := validateAgentResourceText("/settings/text_body", s.TextBody); err != nil {
		return err
	}
	if s.Package != nil {
		return validateAgentResourcePackage(kind, s.Package, agentresources.Digest([]byte(s.TextBody)), s.RequiredTools)
	}
	return nil
}

// encoding/json replaces invalid UTF-8 and unmatched UTF-16 surrogates. Reject
// them here so accepted text is preserved byte for byte after JSON decoding.
type agentResourceInputText string

func (s *agentResourceInputText) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !utf8.Valid(data) || strings.ContainsRune(value, utf8.RuneError) && !validAgentResourceSurrogates(data) {
		return errors.New("invalid Unicode in resource text")
	}
	*s = agentResourceInputText(value)
	return nil
}

func validAgentResourceSurrogates(data []byte) bool {
	// The JSON decoder has already checked the escape syntax and its bounds.
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if data[i] != 'u' {
			continue
		}
		unit, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		i += 4
		if unit >= 0xdc00 && unit <= 0xdfff {
			return false
		}
		if unit >= 0xd800 && unit <= 0xdbff {
			if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
				return false
			}
			low, _ := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

type agentResourceInputSettings struct {
	Slug          string                  `json:"slug"`
	Name          agentResourceInputText  `json:"name"`
	Description   *agentResourceInputText `json:"description"`
	ContentFormat string                  `json:"content_format"`
	TextBody      agentResourceInputText  `json:"text_body"`
	RequiredTools []string                `json:"required_tools"`
	Package       *agentresources.Package `json:"package,omitempty"`
}

func (s *agentResourceInputSettings) UnmarshalJSON(data []byte) error {
	type settingsFields agentResourceInputSettings
	input := struct {
		*settingsFields
		Package json.RawMessage `json:"package"`
	}{settingsFields: (*settingsFields)(s)}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&input); err != nil {
		return err
	}
	var err error
	s.Package, err = decodeAgentResourcePackage(input.Package)
	return err
}

func (s *agentResourceInputSettings) hasPackage() bool { return s != nil && s.Package != nil }

func (s *agentResourceInputSettings) validated(kind string) (AgentResourceSettings, error) {
	if s == nil {
		return AgentResourceSettings{}, invalidAgentResourceField("/settings", "settings is required")
	}
	if s.Description == nil {
		return AgentResourceSettings{}, invalidAgentResourceField("/settings/description", "description is required")
	}
	settings := AgentResourceSettings{
		Slug: s.Slug, Name: string(s.Name), Description: string(*s.Description), ContentFormat: s.ContentFormat,
		TextBody: string(s.TextBody), RequiredTools: s.RequiredTools, Package: s.Package,
	}
	return settings, settings.validate(kind)
}

type storedAgentResourceDraft struct {
	AgentResourceDraft
	editorIDs          []string
	dependencyHash     []byte
	reviewCredentialID string
	reviewLDAPConfigID string
	reviewLDAPGroups   []string
	reviewWorkbench    bool
}

func (op *operation) openAgentResourceDraft(r storedAgentResource, reviewRequired bool) (storedAgentResourceDraft, error) {
	d := storedAgentResourceDraft{AgentResourceDraft: AgentResourceDraft{
		ResourceID: r.ResourceID, DraftVersion: r.draftVersion, State: "draft", ReviewRequired: reviewRequired,
		RudyEvidenceRequired: r.rudyEvidence,
	}}
	var settings, author, preflight, review []byte
	if err := op.row(`SELECT COALESCE(base_revision,0),settings,text_sha256,text_size_bytes,author,editor_ids,
		updated_at,change_reason_code,preflight,dependency_hash,review,review_credential_id,review_ldap_config_id,review_ldap_groups,review_workbench_grant
		FROM gateway_agent_resource_drafts WHERE resource_id=$1`, r.ResourceID).
		Scan(&d.BaseRevision, &settings, &d.TextSHA256, &d.TextSizeBytes, &author, pq.Array(&d.editorIDs),
			&d.UpdatedAt, &d.ChangeReasonCode, &preflight, &d.dependencyHash, &review, &d.reviewCredentialID,
			&d.reviewLDAPConfigID, pq.Array(&d.reviewLDAPGroups), &d.reviewWorkbench); err != nil {
		return d, err
	}
	asUTC(&d.UpdatedAt)
	for _, column := range []struct {
		data   []byte
		target any
	}{{settings, &d.Settings}, {author, &d.Author}, {preflight, &d.Preflight}, {review, &d.Review}} {
		if len(column.data) != 0 {
			if err := json.Unmarshal(column.data, column.target); err != nil {
				return d, err
			}
		}
	}
	if d.Review != nil {
		d.State = d.Review.Decision
	}
	d.ReviewRequired = d.ReviewRequired || d.Settings.Package != nil
	if !d.ReviewRequired && r.ProjectID != "" {
		if err := op.row("SELECT EXISTS(SELECT FROM gateway_registration_decisions WHERE workspace_id=$1 AND project_id=$2 AND action='derive' AND outcome->>'managedResourceId'=$3)", r.workspaceID, r.ProjectID, r.ResourceID).Scan(&d.ReviewRequired); err != nil {
			return d, err
		}
	}
	if !d.ReviewRequired {
		var err error
		d.ReviewRequired, err = op.rudyResourceExpandsTools(r, d.Settings)
		return d, err
	}
	return d, nil
}

func (op *operation) saveAgentResourceDraft(d storedAgentResourceDraft) error {
	settings, err := json.Marshal(d.Settings)
	if err != nil {
		return err
	}
	author, err := json.Marshal(d.Author)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_resource_drafts
		(resource_id,base_revision,settings,text_sha256,text_size_bytes,author,editor_ids,updated_at,change_reason_code)
		VALUES ($1,NULLIF($2::bigint,0),$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (resource_id) DO UPDATE SET base_revision=excluded.base_revision,settings=excluded.settings,
		text_sha256=excluded.text_sha256,text_size_bytes=excluded.text_size_bytes,author=excluded.author,
		editor_ids=excluded.editor_ids,updated_at=excluded.updated_at,change_reason_code=excluded.change_reason_code,
		preflight=NULL,dependency_hash=NULL,review=NULL,review_credential_id='',review_ldap_config_id='',review_ldap_groups=NULL,review_workbench_grant=false`,
		d.ResourceID, d.BaseRevision, settings, d.TextSHA256, d.TextSizeBytes, author,
		pq.Array(d.editorIDs), d.UpdatedAt, d.ChangeReasonCode)
	return err
}

func (op *operation) nextAgentResourceDraftVersion(r storedAgentResource) (int64, error) {
	var version int64
	err := op.row(`UPDATE gateway_agent_resources SET draft_version=draft_version+1
		WHERE id=$1 AND draft_version=$2 RETURNING draft_version`, r.ResourceID, r.draftVersion).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errAgentResourceDraftVersion
	}
	return version, err
}

func (op *operation) auditAgentResourceDraft(d AgentResourceDraft) {
	op.event.ResourceID, op.event.DraftVersion = d.ResourceID, d.DraftVersion
	op.event.ChangeReasonCode = d.ChangeReasonCode
}

func getAgentResourceDraft(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	governance, err := op.agentResourceGovernance(projectID)
	if err != nil {
		return reply{}, err
	}
	draft, err := op.openAgentResourceDraft(r, governance.Enabled)
	return respond(http.StatusOK, draft.AgentResourceDraft), missing(err)
}

type createdAgentResource struct {
	Resource AgentResource      `json:"resource"`
	Draft    AgentResourceDraft `json:"draft"`
}

func createAgentResource(op *operation, projectID string) (reply, error) {
	governance, err := op.agentResourceDraftAccess(projectID, false)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Kind             string                      `json:"kind"`
		Settings         *agentResourceInputSettings `json:"settings"`
		ChangeReasonCode string                      `json:"change_reason_code"`
		Key              string                      `json:"idempotency_key"`
		RudyEvidence     bool                        `json:"rudy_evidence_required,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if (body.Settings.hasPackage() || body.RudyEvidence) && !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	return op.idempotentAgentResourceMutation(body.Key, body, func() (reply, error) {
		if !validAgentResourceKind(body.Kind) {
			return reply{}, invalidAgentResourceField("/kind", "Invalid agent resource kind")
		}
		if !validID(body.ChangeReasonCode) {
			return reply{}, invalidAgentResourceField("/change_reason_code", "Invalid change_reason_code")
		}
		settings, err := body.Settings.validated(body.Kind)
		if err != nil {
			return reply{}, err
		}
		if body.RudyEvidence && (projectID == "" || settings.Package != nil) {
			return reply{}, invalidAgentResourceField("/rudy_evidence_required", "Rudy evidence requires a Project-owned text resource")
		}
		id, err := randomID("agent-resource-")
		if err != nil {
			return reply{}, err
		}
		r := AgentResource{
			ResourceID: id, ProjectID: projectID, Scope: agentResourceScope(projectID), Kind: body.Kind,
			Slug: settings.Slug, Name: settings.Name, Description: settings.Description, Status: "active", CreatedAt: op.now,
		}
		if _, err := op.exec(`INSERT INTO gateway_agent_resources (id,workspace_id,project_id,kind,created_at,rudy_evidence_required)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, nilID(op.event.WorkspaceID), nilID(projectID), body.Kind, op.now, body.RudyEvidence); err != nil {
			return reply{}, err
		}
		d := storedAgentResourceDraft{AgentResourceDraft: AgentResourceDraft{
			ResourceID: id, DraftVersion: 1, Author: op.actor.Actor, ReviewRequired: governance.Enabled || settings.Package != nil,
			RudyEvidenceRequired: body.RudyEvidence,
		}, editorIDs: []string{}}
		d.replaceSettings(settings, body.ChangeReasonCode, op.now)
		d.ReviewRequired = d.ReviewRequired || body.RudyEvidence && len(settings.RequiredTools) > 0
		if err := op.saveAgentResourceDraft(d); err != nil {
			return reply{}, err
		}
		op.auditAgentResourceDraft(d.AgentResourceDraft)
		return respond(http.StatusCreated, createdAgentResource{Resource: r, Draft: d.AgentResourceDraft}), nil
	})
}

func (d *storedAgentResourceDraft) replaceSettings(settings AgentResourceSettings, reason string, at time.Time) {
	d.Settings = settings
	d.TextSHA256, d.TextSizeBytes = agentresources.Digest([]byte(settings.TextBody)), len(settings.TextBody)
	d.ChangeReasonCode, d.UpdatedAt = reason, at
	d.State, d.Preflight, d.Review = "draft", nil, nil
}

func putAgentResourceDraft(op *operation, projectID string) (reply, error) {
	governance, err := op.agentResourceDraftAccess(projectID, false)
	if err != nil {
		return reply{}, err
	}
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	if r.Archive != nil {
		return reply{}, errAgentResourceArchived
	}
	var body struct {
		BaseRevision         *int64                      `json:"base_revision"`
		ExpectedDraftVersion *int64                      `json:"expected_draft_version"`
		Settings             *agentResourceInputSettings `json:"settings"`
		ChangeReasonCode     string                      `json:"change_reason_code"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	named := op.namedReleaseActor()
	if (r.rudyEvidence || body.Settings.hasPackage()) && !named {
		return reply{}, errForbidden
	}
	if body.BaseRevision == nil || *body.BaseRevision < 0 {
		return reply{}, invalidAgentResourceField("/base_revision", "A non-negative base_revision is required")
	}
	if body.ExpectedDraftVersion == nil || *body.ExpectedDraftVersion < 0 {
		return reply{}, invalidAgentResourceField("/expected_draft_version", "A non-negative expected_draft_version is required")
	}
	if !validID(body.ChangeReasonCode) {
		return reply{}, invalidAgentResourceField("/change_reason_code", "Invalid change_reason_code")
	}
	if *body.BaseRevision != r.LatestRevision {
		return reply{}, errAgentResourceBase
	}
	d, err := op.openAgentResourceDraft(r, governance.Enabled)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if *body.ExpectedDraftVersion != 0 {
			return reply{}, errAgentResourceDraftVersion
		}
		d.BaseRevision, d.Author, d.editorIDs = r.LatestRevision, op.actor.Actor, []string{}
	case err != nil:
		return reply{}, err
	case d.Settings.Package != nil && !named:
		return reply{}, errForbidden
	case *body.ExpectedDraftVersion != d.DraftVersion:
		return reply{}, errAgentResourceDraftVersion
	case d.Author.Kind != "human" && named:
		d.Author = op.actor.Actor
	case named && op.actor.Actor.ID != d.Author.ID && !slices.Contains(d.editorIDs, op.actor.Actor.ID):
		d.editorIDs = append(d.editorIDs, op.actor.Actor.ID)
	}
	settings, err := body.Settings.validated(r.Kind)
	if err != nil {
		return reply{}, err
	}
	d.DraftVersion, err = op.nextAgentResourceDraftVersion(r)
	if err != nil {
		return reply{}, err
	}
	wasPackage := d.Settings.Package != nil
	d.replaceSettings(settings, body.ChangeReasonCode, op.now)
	d.ReviewRequired = governance.Enabled || settings.Package != nil
	if !d.ReviewRequired {
		d.ReviewRequired, err = op.rudyResourceExpandsTools(r, settings)
		if err != nil {
			return reply{}, err
		}
	}
	if err := op.saveAgentResourceDraft(d); err != nil {
		return reply{}, err
	}
	if wasPackage {
		if err := op.pruneAgentResourceDraftAttachments(d); err != nil {
			return reply{}, err
		}
	}
	op.auditAgentResourceDraft(d.AgentResourceDraft)
	return respond(http.StatusOK, d.AgentResourceDraft), nil
}
