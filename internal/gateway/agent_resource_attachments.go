package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

const (
	agentResourceBinaryType  = "application/octet-stream"
	agentResourceUploadRoute = "/draft/attachments/{sha256}"
)

var errAgentResourceAttachmentMissing = &apiError{http.StatusConflict, "resource_attachment_missing", "Declared attachment content is unavailable"}

type agentResourceAssetReply []byte

type agentResourceUploadKey struct{}

type agentResourceUpload struct {
	data   []byte
	sha256 string
	err    error
}

func (g *Gateway) agentResourcePackageRoutes() {
	g.agentResourceRoute("PUT /v1/admin/agent-resources/{resource_id}/draft/attachments/{sha256}", agentResourceManagerGate, "agent_resource.attachment.upload", putAgentResourceAttachment)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/versions/{revision}/attachments/{sha256}", agentResourceManagerGate, "", getAgentResourceAttachment)
	g.agentResourceRoute("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft/attachments/{sha256}", agentResourceManagerGate, "agent_resource.attachment.upload", putAgentResourceAttachment)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/versions/{revision}/attachments/{sha256}", agentResourceManagerGate, "", getAgentResourceAttachment)
	g.route("GET /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/attachments/{asset_id}", gateNode, "", getAttemptAgentResourceAttachment)
}

func validateAgentResourceBinaryHeaders(r *http.Request) error {
	if len(r.Header.Values("Range")) != 0 {
		return invalid("Attachment transfers do not support Range")
	}
	for _, header := range r.Header.Values("Content-Encoding") {
		for _, encoding := range strings.Split(header, ",") {
			if !strings.EqualFold(strings.TrimSpace(encoding), "identity") {
				return invalid("Expected raw attachment bytes without content encoding")
			}
		}
	}
	return nil
}

// Read and fingerprint network bytes before execute obtains the scheduling lock.
// The handler reports a validation error only after checking the target scope.
func bufferAgentResourceUpload(w http.ResponseWriter, r *http.Request) *http.Request {
	upload := readAgentResourceUpload(w, r)
	return r.WithContext(context.WithValue(r.Context(), agentResourceUploadKey{}, upload))
}

func readAgentResourceUpload(w http.ResponseWriter, r *http.Request) agentResourceUpload {
	if err := validateAgentResourceBinaryHeaders(r); err != nil {
		return agentResourceUpload{err: err}
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != agentResourceBinaryType || r.Body == nil {
		return agentResourceUpload{err: invalid("Expected application/octet-stream attachment bytes")}
	}
	if r.ContentLength > agentresources.MaxAssetBytes {
		return agentResourceUpload{err: agentResourceUploadTooLarge(r.ContentLength)}
	}
	if measured, ok := w.(*metricResponse); ok {
		w = measured.ResponseWriter
	}
	reader := http.MaxBytesReader(w, r.Body, agentresources.MaxAssetBytes)
	defer reader.Close()
	data, err := io.ReadAll(reader)
	var oversized *http.MaxBytesError
	switch {
	case errors.As(err, &oversized):
		return agentResourceUpload{err: agentResourceUploadTooLarge(r.ContentLength)}
	case err != nil:
		return agentResourceUpload{err: invalid("Could not read attachment bytes")}
	}
	return agentResourceUpload{data: data, sha256: agentresources.Digest(data)}
}

func agentResourceUploadTooLarge(contentLength int64) *agentResourceError {
	size := int(contentLength)
	err := agentResourceContentTooLarge("/body", agentresources.MaxAssetBytes, size)
	if contentLength <= agentresources.MaxAssetBytes || int64(size) != contentLength {
		err.ActualBytes = nil
	}
	return err
}

func agentResourceAttachmentVersion(r *http.Request, field string) (int64, error) {
	q, err := eventQueryValues(r.URL.RawQuery, field)
	if err != nil {
		return 0, err
	}
	version, err := strconv.ParseInt(q.Get(field), 10, 64)
	if err != nil || version < 1 {
		return 0, invalid("A positive " + field + " is required")
	}
	return version, nil
}

func putAgentResourceAttachment(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	if r.Archive != nil {
		return reply{}, errAgentResourceArchived
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	version, err := agentResourceAttachmentVersion(op.request, "expected_draft_version")
	if err != nil {
		return reply{}, err
	}
	draft, err := op.expectedAgentResourceDraft(r, version, agentResourceGovernance{})
	if err != nil {
		return reply{}, err
	}
	if draft.State == "rejected" {
		return reply{}, errReleaseRejected
	}
	digest := op.request.PathValue("sha256")
	if !agentResourcePackageDigest.MatchString(digest) {
		return reply{}, invalid("Invalid attachment SHA-256")
	}
	var size int
	if pkg := draft.Settings.Package; pkg != nil {
		for _, attachment := range pkg.Attachments {
			if attachment.SHA256 == digest {
				size = attachment.SizeBytes
				break
			}
		}
	}
	if size == 0 {
		return reply{}, errNotFound
	}
	upload, ok := op.request.Context().Value(agentResourceUploadKey{}).(agentResourceUpload)
	if !ok {
		return reply{}, errInternal
	}
	if upload.err != nil {
		return reply{}, upload.err
	}
	if upload.sha256 != digest {
		return reply{}, &apiError{http.StatusConflict, "resource_digest_mismatch", "Attachment SHA-256 differs"}
	}
	if len(upload.data) != size {
		return reply{}, &apiError{http.StatusConflict, "resource_digest_mismatch", "Attachment size differs from the draft"}
	}
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_blobs (sha256,size_bytes,content)
		VALUES ($1,$2,$3) ON CONFLICT (sha256) DO NOTHING`, digest, size, upload.data); err != nil {
		return reply{}, err
	}
	result, err := op.exec(`INSERT INTO gateway_agent_resource_draft_attachments (resource_id,sha256)
		VALUES ($1,$2) ON CONFLICT DO NOTHING`, r.ResourceID, digest)
	if err != nil {
		return reply{}, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	if inserted == 0 {
		op.event.Action = ""
	}
	return respond(http.StatusNoContent, nil), nil
}

func (op *operation) draftAgentResourceAttachmentProblems(d storedAgentResourceDraft) ([]AgentResourceProblem, error) {
	rows, err := op.rows(`SELECT a.sha256,b.size_bytes FROM gateway_agent_resource_draft_attachments a
		JOIN gateway_agent_resource_blobs b USING (sha256) WHERE a.resource_id=$1`, d.ResourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sizes := make(map[string]int)
	for rows.Next() {
		var digest string
		var size int
		if err := rows.Scan(&digest, &size); err != nil {
			return nil, err
		}
		sizes[digest] = size
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	problems := []AgentResourceProblem{}
	for i, attachment := range d.Settings.Package.Attachments {
		if sizes[attachment.SHA256] != attachment.SizeBytes {
			problems = append(problems, AgentResourceProblem{
				Code: errAgentResourceAttachmentMissing.Code, Field: fmt.Sprintf("/settings/package/attachments/%d/sha256", i),
			})
		}
	}
	return problems, nil
}

func (op *operation) pruneAgentResourceDraftAttachments(d storedAgentResourceDraft) error {
	var attachments []agentresources.Attachment
	if d.Settings.Package != nil {
		attachments = d.Settings.Package.Attachments
	}
	digests := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		digests = append(digests, attachment.SHA256)
	}
	_, err := op.exec(`DELETE FROM gateway_agent_resource_draft_attachments a
		WHERE a.resource_id=$1 AND NOT (a.sha256=ANY($2::text[]))`, d.ResourceID, pq.Array(digests))
	return err
}

// Called in the publish transaction after checking the draft's attachment
// dependencies and before closing the draft.
func (op *operation) publishAgentResourceAttachments(resourceID string, revision int64) error {
	_, err := op.exec(`INSERT INTO gateway_agent_resource_version_attachments (resource_id,revision,sha256)
		SELECT resource_id,$2,sha256 FROM gateway_agent_resource_draft_attachments WHERE resource_id=$1`, resourceID, revision)
	return err
}

func getAgentResourceAttachment(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	revision, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	digest := op.request.PathValue("sha256")
	if !agentResourcePackageDigest.MatchString(digest) {
		return reply{}, invalid("Invalid attachment SHA-256")
	}
	if err := validateAgentResourceBinaryHeaders(op.request); err != nil {
		return reply{}, err
	}
	var data []byte
	err = op.row(`SELECT b.content FROM gateway_agent_resource_version_attachments a
		JOIN gateway_agent_resource_blobs b USING (sha256) WHERE a.resource_id=$1 AND a.revision=$2 AND a.sha256=$3`,
		r.ResourceID, revision, digest).Scan(&data)
	return respond(http.StatusOK, agentResourceAssetReply(data)), missing(err)
}
