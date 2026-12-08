package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
)

func TestGA9KeyLeakDelivery(t *testing.T) {
	cfg := governanceTestConfig(t)
	primary := governanceTestGateway(t, cfg, "", "ga10-operator")
	peer := governanceTestGateway(t, cfg, "", "ga10-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	issued := issueConsumerEventKey(t, ctx, primary)
	if issued.Token == "" || issued.Key.ID == "" || issued.Key.LineageID == "" {
		t.Fatal("fixture Key issuance failed")
	}

	var signingKey atomic.Pointer[[]byte]
	received := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := signingKey.Load()
		if key == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(r.Body)
		if _, valid := receiver.Verify(r.Header, body, time.Now(), [][]byte{*key}); err != nil || !valid {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case received <- body:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	const subscriptionPath = "/v1/admin/event-subscriptions/ga9-receiver"
	var subscription struct{ Secret string }
	ga10API(t, ctx, primary, http.MethodPut, subscriptionPath, map[string]any{
		"url": server.URL + "/events", "project_id": ga10Project, "event_types": []string{"key.leaked"}, "enabled": true,
	}, http.StatusOK, &subscription)
	key := []byte(subscription.Secret)
	signingKey.Store(&key)

	const source = "synthetic-scan"
	var report struct {
		Matched   bool
		KeyID     string `json:"key_id"`
		ProjectID string `json:"project_id"`
	}
	ga10API(t, ctx, primary, http.MethodPost, "/v1/admin/security/leaked-tokens",
		map[string]string{"token": issued.Token, "source": source}, http.StatusOK, &report)
	if !report.Matched || report.KeyID != issued.Key.ID || report.ProjectID != ga10Project {
		t.Fatal("Gateway did not match the reported Key")
	}
	delivery := waitConsumerEventDelivery(t, ctx, peer, subscriptionPath, 1)
	var body []byte
	select {
	case body = <-received:
	case <-ctx.Done():
		t.Fatal("signed leak event was not received")
	}
	var event struct {
		ID, Type     string
		Version      int
		ProjectID    string    `json:"project_id"`
		OccurredAt   time.Time `json:"occurred_at"`
		WorkspaceIDs []string  `json:"workspace_ids"`
		Subject      struct {
			Kind, ID  string
			LineageID string `json:"lineage_id"`
		}
		Data map[string]string
	}
	if json.Unmarshal(body, &event) != nil || event.ID == "" || event.ID != delivery.EventID ||
		event.Type != "key.leaked" || event.Version != 1 || event.ProjectID != ga10Project || event.OccurredAt.IsZero() ||
		len(event.WorkspaceIDs) != 1 || event.WorkspaceIDs[0] != "reports" ||
		event.Subject.Kind != "key" || event.Subject.ID != issued.Key.ID || event.Subject.LineageID != issued.Key.LineageID ||
		len(event.Data) != 1 || event.Data["source"] != source {
		t.Fatal("signed event does not match the v1 leak envelope")
	}
	if bytes.Contains(body, []byte(issued.Token)) || bytes.Contains(body, key) {
		t.Fatal("event contained private credential material")
	}
}

func TestGA9KeyLeakBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_LEAK_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_LEAK_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga10-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	issued := issueConsumerEventKey(t, ctx, base)
	if issued.Token == "" || issued.Key.ID == "" {
		t.Fatal("browser fixture Key issuance failed")
	}
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-leak-browser.py", base, issued.Key.ID)
	command.Stdin = strings.NewReader(issued.Token)
	output, err := command.CombinedOutput()
	if bytes.Contains(output, []byte(issued.Token)) {
		t.Fatal("browser output contained private credential material")
	}
	if err != nil {
		t.Fatalf("GA9 browser failed: %s", output)
	}
	t.Log(string(output))
}
