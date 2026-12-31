# OpenCode integration example (outbound agent + `corgi-bridge mcp`)

English | [繁體中文](README.zh-TW.md)

This example connects **OpenCode** to the Corgi Agent Gateway through `corgi-bridge mcp` and the [standard Skill](../../skills/corgi-agent/SKILL.md), without changing the framework's source, as a **Worker Agent** or **AI Manager**.

> For the full architecture, extension contracts and security boundaries, see the [upstream agent integration guide](../../docs/en/guides/upstream-agent-integration.md).

## Architecture and credential boundaries

- **Direct LLM inference**: OpenCode connects directly to your existing LLM gateway with `LLM_GATEWAY_BASE_URL` and `LLM_GATEWAY_API_KEY` from `opencode.json`. Corgi does not proxy LLM traffic.
- **Separate Corgi channel**: only the `corgi-bridge` child process reads `CORGI_AGENT_TOKEN` (or `--token-file`) and puts it in the `Authorization` header of the Gateway WebSocket or long poll. It never appears in standard output or MCP tool results.

## Files

| File | Purpose |
| --- | --- |
| `opencode.json` | OpenCode settings that load `../../skills/corgi-agent/SKILL.md`, the external LLM gateway and `corgi-bridge mcp` |
| `agent-card.worker.json` | Standard A2A `AgentCard` for the Worker role (with `agent-runtime/v1` and `usage/v1`) |
| `agent-card.manager.json` | Standard A2A `AgentCard` for the AI Manager role (also declares `manager-dispatch/v1`) |
| `start-worker.sh` | Sample script that starts the Worker (`DRY_RUN=1` tests `corgi-bridge` alone) |
| `start-manager.sh` | Sample script that starts the AI Manager (isolates the credential with `--token-file`) |

## Quick start

### 1. Prepare the binary and environment variables

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"
```

### 2. Start as a Worker

```sh
# Check the bridge connection and AgentCard registration first (Ctrl+C to stop)
DRY_RUN=1 ./start-worker.sh

# Start the OpenCode Worker for one task
./start-worker.sh
```

`corgi-bridge` exposes four MCP tools to OpenCode: `corgi_wait_task`, `corgi_report_progress`, `corgi_request_input` and `corgi_complete_task`.

### 3. Switch to AI Manager mode

1. In the Corgi admin console, create an outbound agent with `role=manager` and issue a token. Save it as the read-only file `/etc/corgi/manager-token` (`chmod 600`).
2. The start script switches the role with `OPENCODE_CONFIG_CONTENT` and enables only the matching MCP server.
3. Run `./start-manager.sh`. Besides the four basic tools, OpenCode gets `corgi_list_workers` and `corgi_delegate_task`, and can delegate subtasks by `requiredSkills` and `preferredModel` to approved, online Workers in the same project.

## One task per MCP run

Each start opens one role and one slot. Every tool call except taking a task must carry the `attemptId` received with the task. A Worker can take tasks, report progress, ask for more input and complete tasks. A Manager can also list workers and delegate, and both need the `parentTaskId` of the running parent task. A Worker that calls the manager tools directly is refused.

The host must reclaim the process and conversation after completion, a request for input, cancellation or a crash. Supplementary input starts a new process, which restores only state whose identity, scope and task have been checked. A single slot does not isolate conversations. Do not reuse a process until isolation has been verified.
