package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/corgi/sdks/go/admin"
)

func main() {
	timeout := 45 * time.Second
	if os.Getenv("CORGI_SP2_LIVE") == "1" || os.Getenv("CORGI_SP4_LIVE") == "1" || os.Getenv("CORGI_SP5_LIVE") == "1" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	id, err := run(ctx)
	cancel()
	if err != nil {
		var problem *corgi.SDKError
		if os.Getenv("CORGI_SP5_LIVE") == "1" {
			fmt.Fprintln(os.Stderr, "SP5 驗證失敗")
		} else if os.Getenv("CORGI_SP4_LIVE") == "1" {
			fmt.Fprintln(os.Stderr, "SP4 驗證失敗")
		} else if os.Getenv("CORGI_SP3_LIVE") == "1" {
			fmt.Fprintln(os.Stderr, "SP3 驗證失敗")
		} else if errors.As(err, &problem) {
			fmt.Fprintln(os.Stderr, "子專案操作失敗", problem.Code)
		} else {
			fmt.Fprintln(os.Stderr, "子專案操作失敗，請檢查連線與回應")
		}
		os.Exit(1)
	}
	if id != "" {
		fmt.Println(id)
	}
}

func run(ctx context.Context) (string, error) {
	opts := corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Projects: []string{os.Getenv("CORGI_PARENT")}, AllowInsecureHTTP: true, // SDK 僅允許 loopback HTTP。
	}
	external := os.Getenv("CORGI_EXTERNAL_ID")
	if os.Getenv("CORGI_SP5_LIVE") == "1" {
		return "", liveSP5(ctx, opts, external, os.Stdin, os.Stdout)
	}
	client, err := corgi.NewSubprojectClient(ctx, opts)
	if err != nil {
		return "", err
	}
	if id := os.Getenv("CORGI_SP7_TASK_ID"); id != "" {
		return liveSP7(ctx, client, external, id, os.Getenv("CORGI_SP7_CANCEL_ID"))
	}
	if os.Getenv("CORGI_SP4_LIVE") == "1" {
		return "", liveSP4(ctx, client, external, os.Stdin, os.Stdout)
	}
	if os.Getenv("CORGI_SP3_LIVE") == "1" {
		return liveSP3(ctx, client, external)
	}
	if os.Getenv("CORGI_SP2_LIVE") == "1" {
		return "", live(ctx, client, external)
	}
	return create(ctx, client, external)
}

func create(ctx context.Context, client *corgi.SubprojectClient, external string) (string, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	req := corgi.CreateSubprojectRequest{ExternalProjectID: external, Name: "結帳流程測試", IdempotencyKey: hex.EncodeToString(key[:])}
	first, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	replay, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	found, err := client.Subproject(ctx, req.ExternalProjectID)
	if err != nil {
		return "", err
	}
	detail, err := client.GetSubproject(ctx, found.ID)
	if err != nil {
		return "", err
	}
	for _, item := range []*corgi.SubprojectSummary{first, replay, found, &detail.SubprojectSummary} {
		if item.ID != first.ID || item.ParentProjectID != first.ParentProjectID || item.ExternalProjectID != req.ExternalProjectID || item.Status != "PENDING_CONFIGURATION" {
			return "", errors.New("unexpected subproject or status")
		}
	}
	return first.ID, nil
}

func live(ctx context.Context, client *corgi.SubprojectClient, external string) error {
	ids := []string{external, external + "-B"}
	var projects, tasks [2]string
	for i, id := range ids {
		project, err := create(ctx, client, id)
		if err != nil {
			return err
		}
		projects[i] = project
	}
	if projects[0] == projects[1] {
		return errors.New("duplicate project")
	}
	fmt.Println("SP2_CREATED", projects[0], projects[1])
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || input.Text() != "ENABLED" {
		return errors.New("expected ENABLED")
	}
	var children [2]*corgi.Subproject
	for i, id := range ids {
		child, err := client.Open(ctx, id)
		if err != nil {
			return err
		}
		defer child.Close()
		children[i] = child
		detail, err := child.Status(ctx)
		if err != nil {
			return err
		}
		agents := map[string]corgi.AgentStatus{}
		for _, a := range detail.Agents {
			agents[a.Name] = a
		}
		if detail.ID != projects[i] || detail.Status != "PARTIALLY_AVAILABLE" || !agents["writer"].Available || agents["reviewer"].Available || agents["reviewer"].Reason != "agent_not_configured" {
			return errors.New("unexpected partial availability")
		}
	}
	req := corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]string{"note_id": "welcome"})}}}
	for i, child := range children {
		_, err := child.Invoke(ctx, "reviewer", req)
		var problem *corgi.SDKError
		if !errors.As(err, &problem) || problem.Code != "agent_not_configured" || problem.Retryable || problem.ExternalProjectID != ids[i] || problem.AgentName != "reviewer" {
			return errors.New("expected unconfigured reviewer")
		}
	}
	for i, child := range children {
		task, err := child.Invoke(ctx, "writer", req)
		if err != nil {
			return err
		}
		tasks[i] = task.ID
	}
	if tasks[0] == tasks[1] {
		return errors.New("duplicate task")
	}
	fmt.Println("SP2_SENT", tasks[0], tasks[1])
	if !input.Scan() || input.Text() != "CLOSE" {
		return errors.New("expected CLOSE")
	}
	for _, child := range children {
		child.Close()
	}
	fmt.Println("SP2_CLOSED")
	if !input.Scan() || input.Text() != "EXIT" {
		return errors.New("expected EXIT")
	}
	return nil
}

func liveSP3(ctx context.Context, client *corgi.SubprojectClient, external string) (string, error) {
	workspace := os.Getenv("CORGI_WORKSPACE")
	token := os.Getenv("CORGI_ADMIN_TOKEN")
	if token == "" || workspace == "" {
		return "", errors.New("missing admin configuration")
	}
	management, err := admin.NewClient(admin.Config{BaseURL: os.Getenv("CORGI_ADMIN_ENDPOINT"), TokenProvider: corgi.StaticTokenProvider(token), AllowInsecureHTTP: true})
	if err != nil {
		return "", err
	}
	ids := []string{external, "missing", external + "-B", external}
	rows, err := client.SubprojectStatuses(ctx, ids)
	if err != nil {
		return "", err
	}
	a, b := rows[0].Subproject, rows[2].Subproject
	if a == nil || b == nil || a.ID == b.ID || a.ParentProjectID != b.ParentProjectID ||
		a.Revision != 1 || b.Revision != 1 || a.Status != "PENDING_CONFIGURATION" || b.Status != "PENDING_CONFIGURATION" ||
		rows[1].Error == nil || rows[1].Error.Code != "project_inaccessible" ||
		rows[3].Subproject == nil || *rows[3].Subproject != *a {
		return "", errors.New("unexpected initial statuses")
	}

	activate := true
	batch := admin.SubprojectBatchRequest{}
	for i, child := range []*corgi.SubprojectSummary{a, b} {
		suffix := []string{"A", "B"}[i]
		pub := os.Getenv("CORGI_PUBLICATION_" + suffix)
		rev, err := strconv.ParseInt(os.Getenv("CORGI_REVISION_"+suffix), 10, 64)
		if err != nil || rev < 1 || pub == "" {
			return "", errors.New("invalid publication")
		}
		batch.Items = append(batch.Items, admin.SubprojectBatchItem{Activate: &activate, SubprojectBindingsRequest: admin.SubprojectBindingsRequest{
			ProjectID: child.ID, Revision: child.Revision, Bindings: []admin.SubprojectBinding{{Name: "writer", Enabled: true, PublicationID: pub, PublicationRevision: rev}},
		}})
	}

	grants, err := management.ListSubprojectGrants(ctx, workspace, a.ID)
	if err != nil {
		return "", err
	}
	var source *admin.SubprojectGrant
	for i := range grants {
		if grants[i].Derived && grants[i].ProjectID == a.ID {
			if source != nil {
				return "", errors.New("ambiguous derived grant")
			}
			source = &grants[i]
		}
	}
	if source == nil {
		return "", errors.New("missing derived grant")
	}
	grant, err := management.UpdateSubprojectGrant(ctx, workspace, a.ID, source.GrantID, admin.UpdateSubprojectGrantRequest{
		Revision: source.Revision, Rename: true, Archive: true, Reason: "Review and archive",
	})
	if err != nil {
		return "", err
	}
	if grant.GrantID != source.GrantID || grant.ProjectID != a.ID || grant.Revision != source.Revision+1 ||
		!grant.Derived || !grant.Rename || !grant.Archive || grant.Independent || grant.Denied {
		return "", errors.New("unexpected grant")
	}
	renamed, err := client.Rename(ctx, a.ID, "Reviewed", a.Revision)
	if err != nil {
		return "", err
	}
	if renamed.Name != "Reviewed" || renamed.Revision != 2 {
		return "", errors.New("unexpected rename")
	}
	batch.Items[0].Revision = renamed.Revision
	preview, err := management.PreviewSubprojectBindingsBatch(ctx, workspace, batch)
	if err != nil {
		return "", err
	}
	batch.BatchID = preview.BatchID
	for i, row := range preview.Results {
		if row.Error != nil {
			return "", errors.New("preview rejected")
		}
		batch.Items[i].PreviewHash = row.Result.PreviewHash
	}
	applied, err := management.ApplySubprojectBindingsBatch(ctx, workspace, batch)
	if err != nil {
		return "", err
	}
	for _, row := range applied.Results {
		if row.Error != nil || !row.Result.Activated {
			return "", errors.New("activation failed")
		}
	}
	archived, err := client.Archive(ctx, a.ID, "Review complete", applied.Results[0].Result.Revision)
	if err != nil {
		return "", err
	}
	if archived.Status != "ARCHIVED" || archived.Revision != 4 {
		return "", errors.New("unexpected archive")
	}
	final, err := client.SubprojectStatuses(ctx, []string{external, external + "-B"})
	if err != nil {
		return "", err
	}
	first, second := final[0].Subproject, final[1].Subproject
	if first == nil || first.ID != a.ID || first.Status != "ARCHIVED" ||
		second == nil || second.ID != b.ID || second.Status == "ARCHIVED" || second.Revision != 2 {
		return "", errors.New("unexpected final statuses")
	}
	return fmt.Sprintf("SP3_OK %s %s", a.ID, b.ID), nil
}

// The controller performs all administration. Each acknowledgement goes
// directly to stdout so it can advance the next step without waiting for EOF.
func liveSP4(ctx context.Context, client *corgi.SubprojectClient, external string, in io.Reader, out io.Writer) error {
	child, err := client.Open(ctx, external)
	if err != nil {
		return err
	}
	defer child.Close()
	input := bufio.NewScanner(in)
	req := corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]string{"note_id": "welcome"})}}}
	var id string
	var revision int64
	for _, step := range []struct{ command, marker string }{
		{"", "SP4_A1"}, {"PENDING", "SP4_PENDING"}, {"B2", "SP4_B2"}, {"ENABLE", "SP4_SENT"}, {"A3", "SP4_A3"}, {"ENABLE", "SP4_RETURN"}, {"CLOSE", "SP4_CLOSED"},
	} {
		if step.command != "" && (!input.Scan() || input.Text() != step.command) {
			return errors.New("unexpected SP4 command")
		}
		if step.command == "CLOSE" {
			child.Close()
			_, err = fmt.Fprintln(out, step.marker)
			return err
		}
		if step.command != "" {
			if err := child.Refresh(ctx); err != nil {
				return err
			}
		}
		detail, err := child.Status(ctx)
		if err != nil {
			return err
		}
		if id == "" {
			id = detail.ID
		}
		if detail.ID != id || detail.Revision < revision || (step.command != "PENDING" && detail.Revision == revision) {
			return errors.New("unexpected child revision")
		}
		revision = detail.Revision
		writer := false
		for _, a := range detail.Agents {
			if a.Name == "writer" {
				writer = a.Available
			}
		}
		fields := []any{step.marker}
		switch step.command {
		case "B2", "A3":
			if detail.Status != "PENDING_CONFIGURATION" || writer || detail.Configured != 0 {
				return errors.New("expected cleared bindings")
			}
			_, err = child.Invoke(ctx, "writer", req)
			var problem *corgi.SDKError
			if !errors.As(err, &problem) || problem.Code != "agent_not_configured" || problem.Retryable || problem.AgentName != "writer" || problem.ExternalProjectID != external {
				return errors.New("expected unconfigured writer")
			}
		default:
			if !writer || (detail.Status != "PARTIALLY_AVAILABLE" && (step.command != "ENABLE" || detail.Status != "AVAILABLE")) {
				return errors.New("expected available writer")
			}
			if step.command == "" {
				fields = append(fields, id)
			}
			if step.command != "PENDING" {
				task, err := child.Invoke(ctx, "writer", req)
				if err != nil {
					return err
				}
				fields = append(fields, task.ID)
			}
		}
		if _, err = fmt.Fprintln(out, fields...); err != nil {
			return err
		}
	}
	return nil
}

// SP5 keeps one child handle across the transfer. Only the controller changes grants and bindings.
func liveSP5(ctx context.Context, opts corgi.Options, external string, in io.Reader, out io.Writer) error {
	opts.HTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	client, err := corgi.NewSubprojectClient(ctx, opts)
	if err != nil {
		return err
	}
	project, err := client.CreateSubproject(ctx, corgi.CreateSubprojectRequest{ExternalProjectID: external, Name: "結帳流程測試"})
	if err != nil {
		return err
	}
	if project.Status != "PENDING_CONFIGURATION" {
		return errors.New("expected pending project")
	}
	input := bufio.NewScanner(in)
	advance := func(command string, fields ...any) error {
		if _, err := fmt.Fprintln(out, fields...); err != nil {
			return err
		}
		if !input.Scan() || input.Text() != command {
			return fmt.Errorf("expected %s", command)
		}
		return nil
	}
	if err := advance("ENABLED", "SP5_CREATED", project.ID); err != nil {
		return err
	}
	child, err := client.Open(ctx, external)
	if err != nil {
		return err
	}
	defer child.Close()
	revision := project.Revision
	status := func() (*corgi.SubprojectDetail, error) {
		detail, err := child.Status(ctx)
		if err != nil {
			return nil, err
		}
		if detail.ID != project.ID || detail.ParentProjectID != project.ParentProjectID || detail.Revision <= revision {
			return nil, errors.New("unexpected project or revision")
		}
		revision = detail.Revision
		return detail, nil
	}
	req := corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]string{"note_id": "welcome"})}}}
	reject := func(name, code string) error {
		_, err := child.Invoke(ctx, name, req)
		var problem *corgi.SDKError
		if !errors.As(err, &problem) || problem.Code != code || problem.Retryable || problem.AgentName != name || problem.ExternalProjectID != external {
			return fmt.Errorf("expected local rejection: %s", code)
		}
		if _, remote := corgi.IsAPIError(err); remote {
			return errors.New("unexpected remote rejection")
		}
		return nil
	}
	detail, err := status()
	if err != nil {
		return err
	}
	agents := map[string]corgi.AgentStatus{}
	for _, a := range detail.Agents {
		agents[a.Name] = a
	}
	if detail.Status != "PARTIALLY_AVAILABLE" || !agents["writer"].Available || agents["reviewer"].Available || agents["reviewer"].Reason != "agent_not_configured" {
		return errors.New("expected partial availability")
	}
	if err := reject("reviewer", "agent_not_configured"); err != nil {
		return err
	}
	a, err := child.Invoke(ctx, "writer", req)
	if err != nil {
		return err
	}
	if err := advance("MOVED", "SP5_A1", a.ID); err != nil {
		return err
	}
	if err := child.Refresh(ctx); err != nil {
		return err
	}
	detail, err = status()
	if err != nil {
		return err
	}
	if detail.Status != "PENDING_CONFIGURATION" || detail.Configured != 0 || detail.Available != 0 {
		return errors.New("expected cleared bindings")
	}
	if err := reject("writer", "agent_not_configured"); err != nil {
		return err
	}
	if err := advance("RECONFIGURED", "SP5_PENDING"); err != nil {
		return err
	}
	if err := child.Refresh(ctx); err != nil {
		return err
	}
	detail, err = status()
	if err != nil {
		return err
	}
	if detail.Status != "PARTIALLY_AVAILABLE" && detail.Status != "AVAILABLE" {
		return errors.New("expected reconfiguration")
	}
	b, err := child.Invoke(ctx, "writer", req)
	if err != nil {
		return err
	}
	if a.ID == b.ID {
		return errors.New("duplicate task")
	}
	if err := advance("ARCHIVED", "SP5_B2", b.ID); err != nil {
		return err
	}
	detail, err = status()
	if err != nil {
		return err
	}
	if detail.Status != "ARCHIVED" {
		return errors.New("expected archive")
	}
	if err := reject("writer", "project_archived"); err != nil {
		return err
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := checkHistory(ctx, opts, project.ID, id, http.StatusOK); err != nil {
			return err
		}
	}
	if err := advance("REVOKED", "SP5_ARCHIVED"); err != nil {
		return err
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := checkHistory(ctx, opts, project.ID, id, http.StatusNotFound); err != nil {
			return err
		}
	}
	child.Close()
	_, err = fmt.Fprintln(out, "SP5_OK")
	return err
}

// SP5 checks A2A history across transfers. The SP7 requirement route rejects transferred tasks.
func checkHistory(ctx context.Context, opts corgi.Options, project, id string, want int) error {
	endpoint := strings.TrimRight(opts.Endpoint, "/") + "/v1/projects/" + url.PathEscape(project) + "/agents/writer/http/tasks/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+opts.APIKey)
	req.Header.Set("A2A-Version", corgi.A2AProtocolVersion)
	req.Header.Set("Accept", corgi.MediaTypeA2AJSON)
	resp, err := opts.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return fmt.Errorf("unexpected history status %d", resp.StatusCode)
	}
	if want == http.StatusOK {
		var task struct {
			ID string `json:"id"`
		}
		if json.NewDecoder(resp.Body).Decode(&task) != nil || task.ID != id {
			return errors.New("unexpected history task")
		}
	}
	return nil
}

// liveSP7 starts in a new process with only the original selectors and task IDs.
func liveSP7(ctx context.Context, client *corgi.SubprojectClient, external, id, cancelID string) (string, error) {
	if cancelID == "" || cancelID == id {
		return "", errors.New("expected a separate queued task")
	}
	child, err := client.Open(ctx, external)
	if err != nil {
		return "", err
	}
	defer child.Close()
	task, err := child.GetTask(ctx, "writer", id)
	if err != nil {
		return "", err
	}
	output, ok := task.Output.(map[string]any)
	if task.Status.State != "completed" || !ok || output["summary"] != "fixture result" || task.ExecutionReceipt == nil {
		return "", errors.New("unexpected result or missing receipt")
	}
	valid, err := child.VerifyReceipt(ctx, "writer", id, *task.ExecutionReceipt)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", errors.New("unverified receipt")
	}
	canceled, err := child.CancelTask(ctx, "writer", cancelID)
	if err != nil {
		return "", err
	}
	if canceled.Status.State != "canceled" {
		return "", errors.New("expected canceled task")
	}
	return "SP7_OK", nil
}
