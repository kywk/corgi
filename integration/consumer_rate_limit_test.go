package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

type rateLimitProbe struct {
	retryAfter chan int
	transport  http.RoundTripper
}

func (probe rateLimitProbe) RoundTrip(request *http.Request) (*http.Response, error) {
	result, err := probe.transport.RoundTrip(request)
	if err == nil && result.StatusCode == http.StatusTooManyRequests {
		seconds, _ := strconv.Atoi(result.Header.Get("Retry-After"))
		probe.retryAfter <- seconds
	}
	return result, err
}

func TestGA16KeyRateLimitsTwoInstances(t *testing.T) {
	t.Setenv("GATEWAY_INSTANCE_COUNT", "2")
	cfg := governanceTestConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const requests = 24
	apps := make([]*gateway.Gateway, 2)
	servers := make([]*httptest.Server, len(apps))
	for index := range apps {
		server := publicServer(t, &cfg)
		app, err := gateway.OpenWithMetrics(ctx, cfg, gateway.AdminConfig{Identity: func(r *http.Request) (gateway.AdminIdentity, error) {
			actor := "load-fixture-operator"
			if r.Header.Get("X-Integration-Actor") == "fixture-reviewer" {
				actor = "fixture-reviewer"
			}
			return gateway.AdminIdentity{
				Actor:       gateway.Actor{Kind: "human", ID: actor},
				Assignments: []gateway.RoleAssignment{{ID: "operator", Role: "superadmin"}},
			}, nil
		}})
		if err != nil {
			t.Fatal("could not open the two measured Gateway instances")
		}
		t.Cleanup(func() { app.Close() })
		server.Config.Handler = app.Handler()
		server.StartTLS()
		apps[index], servers[index] = app, server
	}
	admin := httptest.NewServer(apps[0].Handler())
	t.Cleanup(admin.Close)
	h := harness{admin: api{base: admin.URL, client: admin.Client(), actor: "fixture-author"}}
	h.createWorkspace(t, governanceWorkspace)
	p := h.createProject(t, governanceWorkspace, governanceSlug, "default", []string{modelID}, nil)
	const agent = "traffic-agent"
	h.configureGatewayModel(t, p.workspace)
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, nil)
	h.assignAgent(t, p, agent)
	h.publish(t, p, agent)
	cardPath := p.cardPath(agent)
	key := h.admin.issueKey(t, "fixture-key", p)
	trafficProject := projectPath(p.workspace, p.id)
	var project gateway.Project
	ga10API(t, ctx, admin.URL, http.MethodGet, trafficProject, nil, 200, &project)
	ceiling := int64(4)
	project.Limits.RateLimitRPS = &ceiling
	ga10API(t, ctx, admin.URL, http.MethodPut, trafficProject+"/policy", object{
		"expected_version": project.PolicyVersion, "policy": project.Policy, "limits": project.Limits,
	}, 200, &project)
	keyPath := governanceKeys + "/" + key.Key.LineageID
	ga10API(t, ctx, admin.URL, http.MethodPatch, keyPath, object{"revision": governanceRevision(t, admin.URL), "rateLimitRps": 4}, 200, nil)
	ceiling = 1
	project.Limits.RateLimitRPS = &ceiling
	ga10API(t, ctx, admin.URL, http.MethodPut, trafficProject+"/policy", object{
		"expected_version": project.PolicyVersion, "policy": project.Policy, "limits": project.Limits,
	}, 200, nil)

	type completedRequest struct {
		instance int
		result   response
		err      error
	}
	retryAfter := make(chan int, requests*len(apps))
	results := make(chan completedRequest, requests*len(apps))
	begin := make(chan struct{})
	for index, server := range servers {
		client := &http.Client{Transport: rateLimitProbe{retryAfter: retryAfter, transport: server.Client().Transport}}
		caller := api{base: server.URL, client: client, token: key.Token}
		for range requests {
			go func() {
				<-begin
				result, err := caller.request(ctx, http.MethodGet, cardPath, nil)
				results <- completedRequest{index, result, err}
			}()
		}
	}
	start := time.Now()
	close(begin)
	accepted, denied := make([]int, len(apps)), make([]int, len(apps))
	for range requests * len(apps) {
		item := <-results
		if item.err != nil {
			t.Fatal("failed to send a load fixture request")
		}
		switch item.result.status {
		case http.StatusOK:
			accepted[item.instance]++
		case http.StatusTooManyRequests:
			var fault struct{ Error struct{ Code string } }
			if json.Unmarshal(item.result.body, &fault) != nil || fault.Error.Code != "rate_limited" {
				t.Fatal("HTTP 429 did not include the frozen rate_limited code")
			}
			denied[item.instance]++
		default:
			t.Fatalf("instance %d returned unexpected HTTP %d", item.instance+1, item.result.status)
		}
	}
	elapsed := time.Since(start)
	close(retryAfter)
	headers := 0
	minDelay, maxDelay := 2, 0
	for seconds := range retryAfter {
		if seconds < 1 || seconds > 2 {
			t.Fatal("expected a whole-second Retry-After within the local refill interval")
		}
		minDelay, maxDelay = min(minDelay, seconds), max(maxDelay, seconds)
		headers++
	}
	expect(t, "429 responses with Retry-After", headers, denied[0]+denied[1])
	// With total RPS 1 and two instances, each bucket starts with capacity 1
	// and can gain at most one new request per two seconds.
	for index := range apps {
		t.Logf("Gateway %d: HTTP 200=%d, HTTP 429=%d", index+1, accepted[index], denied[index])
		if accepted[index] < 1 || accepted[index] > 1+int(elapsed/(2*time.Second)) || denied[index] == 0 {
			t.Fatal("admitted load exceeded the instance share or failed to produce 429")
		}
	}
	t.Logf("Total: %d requests, %d HTTP 429 with Retry-After from %d to %d seconds, elapsed %s",
		requests*len(apps), headers, minDelay, maxDelay, elapsed.Round(time.Millisecond))

	api{base: servers[1].URL, client: servers[1].Client()}.want(t, 200, http.MethodPost, keyPath+"/suspend", object{"reason": "GA17 fixture", "revision": governanceRevision(t, admin.URL)})
	caller := api{base: servers[0].URL, client: servers[0].Client(), token: key.Token}
	wantError(t, caller, http.StatusUnauthorized, "credential_suspended", http.MethodGet, cardPath, nil)
	for index, app := range apps {
		checkTrafficMetrics(t, app, p.id, denied[index])
	}
}

func checkTrafficMetrics(t *testing.T, app *gateway.Gateway, projectID string, denied int) {
	t.Helper()
	fixture, err := os.ReadFile("../contracts/fixtures/consumer-governance/metrics.prom")
	if err != nil {
		t.Fatal("could not load the consumer metrics fixture")
	}
	metrics := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	var observed []string
	for _, line := range strings.Split(metrics.Body.String(), "\n") {
		if strings.HasPrefix(line, "gateway_rate_limited_total") || strings.HasPrefix(line, "gateway_keys_suspended") {
			observed = append(observed, line)
		}
	}
	// The fixture uses a readable example label. Both series must name the issued ID.
	fixture = []byte(strings.ReplaceAll(string(fixture), `project="sample-project"`, `project="`+projectID+`"`))
	var expected []string
	for _, line := range strings.Split(strings.TrimSpace(string(fixture)), "\n") {
		switch {
		case strings.HasPrefix(line, "# TYPE "):
			if !strings.Contains(metrics.Body.String(), line+"\n") {
				t.Fatal("metrics output is missing the expected Prometheus type")
			}
		case strings.HasPrefix(line, "gateway_rate_limited_total"):
			series, _, _ := strings.Cut(line, " ")
			expected = append(expected, series+" "+strconv.Itoa(denied))
		default:
			expected = append(expected, line)
		}
	}
	if strings.Join(observed, "\n") != strings.Join(expected, "\n") {
		t.Fatal("metrics did not match the expected labels and counts")
	}
}

func TestGA16KeyRateLimitsBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_RATE_LIMIT_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_RATE_LIMIT_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "traffic-fixture-operator")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	issued := setupGovernanceKey(t, ctx, base)
	command := exec.CommandContext(ctx, python, "testdata/consumer-rate-limit-browser.py", base, issued.Key.Grants[0].ProjectID, issued.Key.LineageID)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("GA16 browser failed: %s", output)
	} else {
		t.Log(strings.TrimSpace(string(output)))
	}
}
