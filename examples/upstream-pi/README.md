# Pi integration example (outbound agent + `corgi-bridge mcp`)

English | [繁體中文](README.zh-TW.md)

This example uses **Pi** as a lightweight **Worker Agent** or **AI Manager**. It loads the [standard Skill](../../skills/corgi-agent/SKILL.md) and connects to the Corgi Agent Gateway through `corgi-bridge mcp`.

> For the full protocol and deployment topology, see the [upstream agent integration guide](../../docs/en/guides/upstream-agent-integration.md).

## Design points

- **Inference separate from control**: `pi-agent.toml` sets your LLM gateway (`LLM_GATEWAY_BASE_URL`, `LLM_GATEWAY_API_KEY`). Corgi only handles A2A task dispatch, quotas and the `Execution Receipt`.
- **Credential isolation**: the Worker example takes `CORGI_AGENT_TOKEN` from the environment, and the Manager example reads a read-only file with `--token-file`. Only `corgi-bridge` holds either one.

## Files

| File | Purpose |
| --- | --- |
| `pi-agent.toml`, `pi-agent.manager.toml` | Pi Agent settings that mount `../../skills/corgi-agent/SKILL.md` and the external LLM gateway |
| `mcp-config.json`, `mcp-config.manager.json` | Define the `corgi-worker` and `corgi-manager` `corgi-bridge mcp` servers |
| `agent-card.worker.json` | Standard A2A `AgentCard` for the Worker role |
| `agent-card.manager.json` | Standard A2A `AgentCard` for the AI Manager role (with `manager-dispatch/v1`) |
| `start-worker.sh` | Starts the Worker (`DRY_RUN=1` tests `corgi-bridge` alone) |
| `start-manager.sh` | Starts the AI Manager |

## Quick start

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"

# 1. Check the bridge connection and registration
DRY_RUN=1 ./start-worker.sh

# 2. Start the Pi Worker (four MCP tools: wait / progress / request_input / complete)
./start-worker.sh

# 3. Start the Pi AI Manager (six MCP tools: also corgi_list_workers / corgi_delegate_task)
CORGI_TOKEN_FILE=/etc/corgi/pi-manager-token ./start-manager.sh
```

## One task per MCP run

Each start opens one role and one slot. Every tool call except taking a task must carry the `attemptId` received with the task. A Worker can take tasks, report progress, ask for more input and complete tasks. A Manager can also list workers and delegate, and both need the `parentTaskId` of the running parent task. A Worker that calls the manager tools directly is refused.

The host must reclaim the process and conversation after completion, a request for input, cancellation or a crash. Supplementary input starts a new process, which restores only state whose identity, scope and task have been checked. A single slot does not isolate conversations. Do not reuse a process until isolation has been verified.
