package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

const rudySandboxPath = "/rudy-sandbox"

// RunRudySandboxWorker runs the sandbox protocol using a dedicated Worker
// credential. Deployment must approve the exact scopes and limit node egress
// to Gateway. This runner performs no ordinary claims or tool grants.
func RunRudySandboxWorker(ctx context.Context, client *NodeClient) error {
	if client == nil {
		return errors.New("sandbox Worker requires a Gateway client")
	}
	caps := textResourceCapabilities()
	caps.ManifestVersions = append(caps.ManifestVersions, agentresources.PolicyVersion)
	caps.RuntimeCapabilities = []string{agentresources.LayeredLoad, agentresources.GatewayToolsOnly, "egress_isolation"}
	config := ManagerConfig{Kind: "worker", ModelRoute: ModelRouteGateway, Capabilities: []string{rudysandbox.Capability, rudysandbox.TicketCapability}}
	registered, err := client.register(ctx, config, nodeReadiness{AgentResourceCapabilities: caps})
	if err != nil {
		return err
	}
	interval := max(time.Second, time.Duration(registered.HeartbeatIntervalSeconds)*time.Second)
	work, stop := context.WithCancel(ctx)
	defer stop()
	beat := make(chan error, 1)
	go func() {
		beat <- pulseRudySandboxWorker(work, client, caps, config, interval)
		stop()
	}()
	err = client.pollRudySandbox(work)
	stop()
	return errors.Join(err, <-beat)
}

func pulseRudySandboxWorker(ctx context.Context, c *NodeClient, caps *agentresources.Capabilities, config ManagerConfig, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			_, err := c.heartbeat(ctx, false, nodeReadiness{AgentResourceCapabilities: caps}, nil)
			if hasCode(err, "invalid_state") {
				_, err = c.register(ctx, config, nodeReadiness{AgentResourceCapabilities: caps})
			}
			if nodeRejected(err) {
				return err
			}
		}
	}
}

func (c *NodeClient) pollRudySandbox(ctx context.Context) error {
	var claim rudysandbox.Claim
	for ctx.Err() == nil {
		if claim.ClaimID == "" {
			var nonce [16]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				return err
			}
			claim.ClaimID = hex.EncodeToString(nonce[:])
		}
		var assignment rudysandbox.Assignment
		status, err := c.rudySandboxPost(ctx, "/claim", claim, &assignment, 5*time.Second)
		if nodeRejected(err) {
			return err
		}
		if err == nil {
			if status == http.StatusOK {
				if !identifier.MatchString(assignment.RunID) || assignment.WorkerID != c.nodeID {
					return errors.New("sandbox assignment does not match the configured Worker")
				}
				digest := c.executeRudySandbox(ctx, claim, assignment)
				// Release per-run input and fixture references before acknowledging cleanup.
				runID := assignment.RunID
				assignment = rudysandbox.Assignment{}
				cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
				err := c.retryRudySandboxPost(cleanup, "/runs/"+url.PathEscape(runID)+"/finish", rudysandbox.Finish{
					Claim: claim, DraftSHA256: digest,
				}, nil, 2*time.Second)
				done()
				if nodeRejected(err) {
					return err
				}
			}
			claim = rudysandbox.Claim{}
		}
		pause(ctx, time.Second)
	}
	return nil
}

func (c *NodeClient) executeRudySandbox(ctx context.Context, claim rudysandbox.Claim, a rudysandbox.Assignment) string {
	if !a.VerifyDraft() || a.Rounds < 1 || a.Rounds > rudysandbox.MaxRounds || len(a.Cases) == 0 || len(a.Cases) > rudysandbox.MaxCases {
		return ""
	}
	ctx, cancel := context.WithDeadline(ctx, a.Deadline)
	defer cancel()
	path := "/runs/" + url.PathEscape(a.RunID)
	for _, test := range a.Cases {
		if ctx.Err() != nil {
			break
		}
		ticket := func(ctx context.Context, _ int64, _ int, _ json.RawMessage) (string, error) {
			var response rudysandbox.TicketAnswer
			err := c.retryRudySandboxPost(ctx, path+"/ticket", rudysandbox.TicketCall{Claim: claim, CaseID: test.ID}, &response, 9*time.Second)
			if err != nil {
				return "", err
			}
			answer, err := json.Marshal(response)
			return string(answer), err
		}
		_, _, err := a.Run(ctx, test, ticket, func(ctx context.Context, round int64, request agentchat.Request, decode agentchat.Decode) (agentchat.Choice, error) {
			digest, err := rudysandbox.RequestDigest(request)
			if err != nil {
				return agentchat.Choice{}, err
			}
			var response json.RawMessage
			err = c.retryRudySandboxPost(ctx, path+"/model", rudysandbox.ModelCall{Claim: claim, CaseID: test.ID, Round: round, SHA256: digest}, &response, 25*time.Second)
			if err != nil {
				return agentchat.Choice{}, err
			}
			return decode(response)
		})
		if nodeRejected(err) || hasCode(err, "stale_lease") || hasCode(err, "sandbox_policy_changed") {
			break
		}
	}
	return a.Draft.SHA256
}

func (c *NodeClient) retryRudySandboxPost(ctx context.Context, path string, body, result any, timeout time.Duration) error {
	var err error
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		var status int
		status, err = c.rudySandboxPost(ctx, path, body, result, timeout)
		if err == nil || status != 0 && status < 500 && !hasCode(err, "model_request_pending") && !hasCode(err, "sandbox_ticket_busy") {
			return err
		}
		pause(ctx, time.Duration(attempt+1)*250*time.Millisecond)
	}
	return errors.Join(err, ctx.Err())
}

func (c *NodeClient) rudySandboxPost(ctx context.Context, path string, body, result any, timeout time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, _, err := postGateway(ctx, &c.client, c.baseURL+c.nodePath+rudySandboxPath+path, c.token, "", body, result)
	return status, err
}
