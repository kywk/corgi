package gateway

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/whippet/corgi/internal/artifact"
)

type artifactAccess struct{ token, alias, project, task string }
type artifactAccessKey struct{}

func (g *Gateway) artifactIdentity(ctx context.Context, check func(*operation, principal, artifact.Owner) error) (artifact.Owner, error) {
	access, ok := ctx.Value(artifactAccessKey{}).(artifactAccess)
	if !ok || access.token == "" {
		return artifact.Owner{}, artifact.ErrDenied
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return artifact.Owner{}, err
	}
	defer tx.Rollback()
	request := (&http.Request{Method: http.MethodGet, URL: &url.URL{Path: "/artifacts/download"}}).WithContext(ctx)
	request.SetPathValue("project", access.project)
	op := &operation{ctx: ctx, tx: tx, now: now, gateway: g, request: request}
	p, err := op.resolveConsumer(access.token)
	if err != nil {
		return artifact.Owner{}, artifact.ErrDenied
	}
	p, err = op.taskReader(p, access.alias, access.task)
	if err != nil {
		return artifact.Owner{}, artifact.ErrDenied
	}
	owner := artifact.Owner{Workspace: p.WorkspaceID, Project: p.ProjectID, Consumer: p.consumerID, Principal: p.principalID}
	if check != nil {
		if err = check(op, p, owner); err != nil {
			return artifact.Owner{}, err
		}
	}
	return owner, tx.Commit()
}

// Called again after slow object reads. Never trust the owner or alias from a link.
func (g *Gateway) authorizeArtifact(ctx context.Context, owner artifact.Owner, ref artifact.Ref, digest string, parts []artifact.Info) error {
	_, err := g.artifactIdentity(ctx, func(op *operation, p principal, actual artifact.Owner) error {
		if actual != owner || len(parts) == 0 {
			return artifact.ErrDenied
		}
		b, err := loadArtifactBinding(ctx, op.tx, ref, false)
		if err != nil || b.owner != actual || !p.allows("read", b.alias) || textSHA256(string(b.contract.json())) != digest {
			return artifact.ErrDenied
		}
		if alias := ctx.Value(artifactAccessKey{}).(artifactAccess).alias; alias != "" && alias != b.alias {
			return artifact.ErrDenied
		}
		// A closed epoch has no live release. Its immutable contract above
		// remains authoritative even after the same alias is published again.
		if !b.closedEpoch {
			current, err := op.reviewedPublications(Scope{WorkspaceID: owner.Workspace, ProjectID: owner.Project}, b.alias, p.parentProjectID != "")
			if err != nil || len(current) != 1 || textSHA256(string(current[0].Contract.json())) != digest {
				return artifact.ErrDenied
			}
		}
		for _, part := range parts {
			if !artifactMediaAllowed(b.contract, part.Kind, part.MediaType) {
				return artifact.ErrDenied
			}
		}
		return nil
	})
	return err
}

func (g *Gateway) artifactRequest(r *http.Request, alias string) (context.Context, artifact.Owner, error) {
	return g.taskArtifactRequest(r, alias, r.URL.Query().Get("task"))
}

func (g *Gateway) taskArtifactRequest(r *http.Request, alias, task string) (context.Context, artifact.Owner, error) {
	token, ok := bearerToken(r)
	if !ok || len(r.Header.Values("Authorization")) != 1 || g.artifacts == nil {
		return nil, artifact.Owner{}, artifact.ErrDenied
	}
	ctx := context.WithValue(r.Context(), artifactAccessKey{}, artifactAccess{token, alias, r.PathValue("project"), task})
	owner, err := g.artifactIdentity(ctx, nil)
	return ctx, owner, err
}

// DeliverArtifacts is for a terminal protocol response only. Return nil from
// send after writing the entire response, never when merely building a DTO.
func (g *Gateway) DeliverArtifacts(r *http.Request, alias, task string, send func([]artifact.Result) error) error {
	if !publicationAlias.MatchString(alias) || task == "" || send == nil {
		return artifact.ErrInvalid
	}
	ctx, owner, err := g.taskArtifactRequest(r, alias, task)
	if err != nil {
		return err
	}
	return g.artifacts.Deliver(ctx, owner, task, send)
}

type artifactWriter struct {
	w       http.ResponseWriter
	started bool
}

func (out *artifactWriter) Write(b []byte) (int, error) {
	out.started = true
	h := out.w.Header()
	h.Set("Content-Disposition", "attachment")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	n, err := out.w.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = http.NewResponseController(out.w).Flush()
	}
	return n, err
}

func (g *Gateway) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 6 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	for _, key := range []string{"project", "task", "artifact", "part", "expires", "sig"} {
		if len(q[key]) != 1 || q.Get(key) == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	}
	r.SetPathValue("project", q.Get("project"))
	ctx, owner, err := g.artifactRequest(r, "")
	out := &artifactWriter{w: w}
	if err == nil {
		err = g.artifacts.Download(ctx, owner, q, out)
	}
	// Cleanup can fail after transmission. Never append an error to a file.
	if err != nil && !out.started {
		w.WriteHeader(http.StatusNotFound)
	}
}
