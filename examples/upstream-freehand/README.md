# Freehand integration example (`corgi-bridge mcp` and `a2a-proxy`)

English | [繁體中文](README.zh-TW.md)

This example shows two standard ways to connect **Freehand** to the Corgi Agent Gateway:

1. **MCP + Skill (`corgi-bridge mcp`)**: loads the [standard Skill](../../skills/corgi-agent/SKILL.md). Suits Freehand's own tools acting as a **Worker Agent** or **AI Manager**.
2. **Native A2A reverse proxy (`corgi-bridge a2a-proxy`)**: if Freehand already exposes a standard A2A v1.0 HTTP server on a private network or this machine, `a2a-proxy` forwards requests and SSE from the Gateway's reverse channel to `--target-url`. No inbound firewall port has to be opened.

> For the full architecture, extension contracts and security boundaries, see the [upstream agent integration guide](../../docs/en/guides/upstream-agent-integration.md).

## Files

| File | Purpose |
| --- | --- |
| `freehand.mcp.json`, `freehand.mcp.manager.json` | Freehand MCP settings that mount `../../skills/corgi-agent/SKILL.md` and `corgi-bridge mcp` |
| `agent-card.worker.json` | Standard A2A `AgentCard` for the Worker role (with `agent-runtime/v1` and `usage/v1`) |
| `agent-card.manager.json` | Standard A2A `AgentCard` for the AI Manager role (also declares `manager-dispatch/v1`) |
| `start-worker.sh` | Starts the MCP Worker (`DRY_RUN=1` tests the bridge alone) |
| `start-manager.sh` | Starts the MCP AI Manager (isolates the credential with `--token-file`) |
| `start-a2a-proxy.sh` | Starts the `a2a-proxy`, which forwards to a local A2A v1.0 endpoint at `--target-url` |

## Quick start

### 1. Set environment variables

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"
```

### 2. Mode A: start through `corgi-bridge mcp`

```sh
# Check bridge registration alone
DRY_RUN=1 ./start-worker.sh

# Start the Freehand Worker (four MCP tools)
./start-worker.sh

# Start the Freehand AI Manager (six MCP tools, including corgi_list_workers / corgi_delegate_task)
CORGI_TOKEN_FILE=/etc/corgi/freehand-manager-token ./start-manager.sh
```

### 3. Mode B: proxy a local A2A server through `corgi-bridge a2a-proxy`

If an A2A v1.0 server already runs at `http://127.0.0.1:8090` on the private network:

```sh
LOCAL_A2A_URL="http://127.0.0.1:8090" ./start-a2a-proxy.sh
```

`corgi-bridge` connects to the Corgi Gateway over WebSocket, falling back to HTTP long polling when necessary, and forwards tasks it receives to `LOCAL_A2A_URL`. It prefers `SendStreamingMessage` so that SSE is returned live.

## One task per MCP run

Each start opens one role and one slot. Every tool call except taking a task must carry the `attemptId` received with the task. A Worker can take tasks, report progress, ask for more input and complete tasks. A Manager can also list workers and delegate, and both need the `parentTaskId` of the running parent task. A Worker that calls the manager tools directly is refused.

The host must reclaim the process and conversation after completion, a request for input, cancellation or a crash. Supplementary input starts a new process, which restores only state whose identity, scope and task have been checked. A single slot does not isolate conversations. Do not reuse a process until isolation has been verified.
