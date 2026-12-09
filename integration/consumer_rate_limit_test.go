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

const trafficProject = governanceProjectPath
const trafficAgentList = "/v1/agents?workspace_id=reports"

type rateLimitProbe struct {
	retryAfter chan int
}

func (probe rateLimitProbe) RoundTrip(request *http.Request) (*http.Response, error) {
	result, err := http.DefaultTransport.RoundTrip(request)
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
		app, err := gateway.OpenWithMetrics(ctx, cfg, gateway.AdminConfig{Identity: func(*http.Request) (gateway.AdminIdentity, error) {
			return gateway.AdminIdentity{
				Actor:       gateway.Actor{Kind: "human", ID: "load-fixture-operator"},
				Assignments: []gateway.RoleAssignment{{ID: "operator", Role: "superadmin"}},
			}, nil
		}})
		if err != nil {
			t.Fatal("could not open the two measured Gateway instances")
		}
		t.Cleanup(func() { app.Close() })
		server := httptest.NewServer(app.Handler())
		t.Cleanup(server.Close)
		apps[index], servers[index] = app, server
	}
	key := setupGovernanceKey(t, ctx, servers[0].URL)
	var project gateway.Project
	ga10API(t, ctx, servers[0].URL, http.MethodGet, trafficProject, nil, 200, &project)
	ceiling := int64(4)
	project.Limits.RateLimitRPS = &ceiling
	ga10API(t, ctx, servers[0].URL, http.MethodPut, trafficProject+"/policy", object{
		"expected_version": project.PolicyVersion, "policy": project.Policy, "limits": project.Limits,
	}, 200, &project)
	keyPath := trafficProject + "/keys/" + key.Key.ID
	ga10API(t, ctx, servers[0].URL, http.MethodPatch, keyPath, object{"rate_limit_rps": 4}, 200, nil)
	ceiling = 1
	project.Limits.RateLimitRPS = &ceiling
	ga10API(t, ctx, servers[0].URL, http.MethodPut, trafficProject+"/policy", object{
		"expected_version": project.PolicyVersion, "policy": project.Policy, "limits": project.Limits,
	}, 200, nil)

	type completedRequest struct {
		instance int
		result   response
		err      error
	}
	probe := rateLimitProbe{retryAfter: make(chan int, requests*len(apps))}
	client := &http.Client{Transport: probe}
	results := make(chan completedRequest, requests*len(apps))
	begin := make(chan struct{})
	for index, server := range servers {
		caller := api{base: server.URL, client: client, token: key.Token, user: "load-fixture-user"}
		for range requests {
			go func() {
				<-begin
				result, err := caller.request(ctx, http.MethodGet, trafficAgentList, nil)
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
	close(probe.retryAfter)
	headers := 0
	minDelay, maxDelay := 2, 0
	for seconds := range probe.retryAfter {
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

	ga10API(t, ctx, servers[1].URL, http.MethodPost, keyPath+"/suspend", object{"reason": "GA17 fixture"}, 200, nil)
	caller := api{base: servers[0].URL, client: http.DefaultClient, token: key.Token, user: "load-fixture-user"}
	ptError(t, caller, http.StatusUnauthorized, "credential_suspended", http.MethodGet, trafficAgentList, nil)
	for index, app := range apps {
		checkTrafficMetrics(t, app, denied[index])
	}
}

func checkTrafficMetrics(t *testing.T, app *gateway.Gateway, denied int) {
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
	setupGovernanceKey(t, ctx, base)
	command := exec.CommandContext(ctx, python, "testdata/consumer-rate-limit-browser.py", base, ga10Project)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("GA16 browser failed: %s", output)
	} else {
		t.Log(strings.TrimSpace(string(output)))
	}
}
