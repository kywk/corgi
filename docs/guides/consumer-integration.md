# 消費端串接指南

先取得[發布資訊](agent-publication.md)，包含完整 Agent Card URL、HTTP+JSON 基底、MCP URL、別名、工具名、輸入輸出 Schema、範例及保存期限。已知網址可直接使用。瀏覽器只連產品後端，AI Agent 使用另一個已登錄的消費端。兩者皆無需安裝 Corgi SDK 或提供內部 Agent、模型及 Project ID；若 Web 後端希望省去重複實作 A2A 1.0 探索、冪等重試、SSE 串流、大檔下載、OAuth 續期與消費端註冊流程，亦可使用官方提供的三語 SDK（[Go](../../sdks/go/README.md)、[Java](../../sdks/java/README.md)、[Node.js](../../sdks/node/README.md)，設計取捨見 [ADR-0007](../adr/0007-web-consumer-sdks.md)）。

## 授權與身分

以 `P=/v1/admin/workspaces/notes/projects/notes-project` 為例。具 `key.issue` 的管理者用 `GET P/consumers` 查詢綁定，`PUT P/consumers/{consumer_id}` 完整取代一筆設定。`targets` 填發布別名。`discover` 用於探索、`invoke` 送件、`read` 查詢、`resume` 續行、`cancel` 取消，按需授予。下例為 OAuth 服務 `notes-web` 的完整操作權限。

```json
{
  "issuer":"https://idp.example","client_id":"notes-web","enabled":true,
  "actions":["discover","invoke","read","resume","cancel"],"targets":["notes-summary"]
}
```

- **OAuth**　Gateway 設定 `GATEWAY_OAUTH_CONFIG` 的 `issuer`、`audience` 和 `jwks`，使用企業 IdP 核發的 RS256 存取權杖。服務用 `client_credentials`，`sub=client_id`。委派用 `authorization_code`，`sub` 須為不同於 client 的使用者。權杖 `scope` 為空格分隔的動作，取管理授權交集。另以不同 `consumer_id` 和 `client_id` 登錄 AI Agent。金鑰輪替、必要 claims 見[消費端身分契約](../../contracts/agent-consumers.md)。
- **Project Key**　非正式環境用 `POST P/keys` 送[核發範例](../../examples/embedded/key-issue.json)。正式環境用 `POST P/key-requests`，由另一位具 `key.approve` 者 `POST P/key-requests/{request_id}/approve`，申請人再 `POST P/key-requests/{request_id}/issue`。立即保管一次性 `token`。初始授權含所有動作與該 Project 全部別名，交付前用 `lineage_id` 當 `consumer_id`，移除上例的 `issuer` 和 `client_id` 後 PUT 限縮。輪替沿用譜系。[Key 治理操作](consumer-key-governance.md)
- **宿主授權**　每次請求使用 `Authorization: Bearer <憑證>`。Key 和 OAuth 服務權杖代表服務。產品必須持久綁定租戶、登入者、操作、別名、對話及任務，查詢、下載、補件和取消前重驗歸屬。委派時 Gateway 另依已驗證的發行者與使用者隔離。勿把憑證、完整歷史或下載網址回傳瀏覽器。

## Web 後端用 HTTP+JSON

以下使用 Bash、curl、jq。由後端安全注入 `ACCESS_TOKEN`（原始存取權杖或 Key）。`CARD_URL` 換成管理者交付的完整網址，僅信任已核准的 HTTPS 目的地，不跟隨轉址。此範例以 `notes-summary` 的 `text` 輸入及 `summary` 輸出為準，測試前確認有 `discover`、`invoke` 和 `read`。

```bash
set -euo pipefail
: "${ACCESS_TOKEN:?請先注入消費端憑證}"
CARD_URL='https://gateway.example.invalid/corgi/agents/notes-summary/.well-known/agent-card.json'
agent_request() {
  curl -fsS -H "Authorization: Bearer $ACCESS_TOKEN" -H 'A2A-Version: 1.0' "$@"
}
card=$(agent_request "$CARD_URL")
http_base=$(jq -er 'first(.supportedInterfaces[] | select(.protocolVersion=="1.0" and .protocolBinding=="HTTP+JSON") | .url)' <<<"$card")
[[ "$http_base" == "${CARD_URL%/.well-known/agent-card.json}/http" ]] || exit 1
agent_json() {
  agent_request -H 'Accept: application/a2a+json' -H 'Content-Type: application/a2a+json' "$@"
}
body='{"message":{"messageId":"notes-001","role":"ROLE_USER","parts":[{"data":{"text":"週五完成報告"}}]},"configuration":{"returnImmediately":true}}'
sent=$(agent_json --data "$body" "$http_base/message:send")
task_id=$(jq -er '.task.id' <<<"$sent")
task=$(agent_json "$http_base/tasks/$task_id")
jq '{id,contextId,state:.status.state}' <<<"$task"
```

已配置可信 HTTP 基底時可直接指定 `http_base`，省去讀名片步驟。需要分頁探索時才用 `GET /v1/agents`，讀 `items[].card_url`，將 `next_cursor` 編碼為下一頁的 `cursor`。[目錄契約](../../contracts/http-v1.md#消費端)

- **立即回傳或等待**　送件讀 `task.id`，查詢直接回 Task。省略 `configuration` 會等待中斷、終態或等待逾時。HTTP 成功後都要判斷 `status.state`。`TASK_STATE_SUBMITTED` 或 `TASK_STATE_WORKING` 時退避重查。已知任務 ID 就查詢原任務。
- **斷線及去重**　先保存每次業務操作的 `messageId` 及本文。送件回應遺失時用同一主體、別名及原本文重送。新操作換新 ID。不可用同一 ID 修改業務內容，也別因結果未知就另送新工作。
- **補件與授權**　`TASK_STATE_INPUT_REQUIRED` 時沿用原任務和對話，使用新訊息 ID 與單一 `data` Part。下例處理上次查詢的 `task`，仍在執行時先重新查詢並更新變數。補件分支僅供支援補件且接受 `text` 的發布。`TASK_STATE_AUTH_REQUIRED` 時先循外部授權流程完成授權，以同一主體續行，勿把權杖放入訊息。終態不能重開，多輪追問僅保留 `contextId`。
- **串流與取消**　確認名片支援串流才用 `POST /message:stream`，接受 `text/event-stream`。斷線先查最新狀態，尚未終止才 `POST /tasks/{id}:subscribe`。需要取消時執行 `agent_json --data '{}' "$http_base/tasks/$task_id:cancel"`，繼續追到終態。等待逾時與斷線都不會自行取消。
- **終態與成果**　`TASK_STATE_FAILED`、`TASK_STATE_REJECTED`、`TASK_STATE_CANCELED` 皆停止輪詢。`TASK_STATE_COMPLETED` 後核對 `artifacts[].parts[]`、數量及 Schema。只取核准的 `data`、文字或檔案。大檔用相同授權在期限內向可信 Gateway 下載，保留簽章查詢字串。依保存政策及時處理結果，清除後不可假定能重讀。

```bash
case $(jq -er '.status.state' <<<"$task") in
  TASK_STATE_INPUT_REQUIRED)
    followup=$(jq -c '{message:{taskId:.id,contextId:.contextId,messageId:"notes-002",
      role:"ROLE_USER",parts:[{data:{text:"補充資訊：限一段"}}]}}' <<<"$task")
    agent_json --data "$followup" "$http_base/message:send" | jq '.task.status.state'
    ;;
  TASK_STATE_COMPLETED)
    jq -er '[.artifacts[].parts[].data.summary | select(type=="string")] | if length==1 then .[0] else error("摘要數量不符") end' <<<"$task"
    ;;
esac
```

## AI Agent 用 A2A 或 MCP

**委派工作**　使用 AI Agent 自己的 Bearer 讀名片，選用 `supportedInterfaces` 的 1.0 綁定。HTTP+JSON 同上。選 `JSONRPC` 時向該介面 URL POST `application/json`，帶 `A2A-Version: 1.0`。`SendMessage` 的 `params` 是上方完整送件本文，取 `result.task`。同一主體也可跨綁定查詢剛才的任務。

```json
{"jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"替換為該主體的任務 ID"}}
```

先查 `error` 再讀 `result.status.state`。RPC `id` 只配對回應。不可見任務回 `-32001`，同一訊息改內容回 `-32602`。支援推播時在受理後才登錄核准的回呼目的地。[A2A 契約](../../contracts/a2a.md)

**使用工具**　將支援 `2026-07-28` 的 MCP SDK 設為 Streamable HTTP，連 `https://gateway.example.invalid/corgi/mcp`，每次附上消費端 Bearer。OAuth 部署可從 `WWW-Authenticate` 的 `resource_metadata` 找到授權伺服器。由 SDK 處理協議版本與能力協商，依序執行下列操作。

1. `tools/list` 核對工具名、`inputSchema` 與 `outputSchema`。未協商 Tasks 時不會列出需補件的工具。
2. `tools/call` 傳入 `{"name":"notes_summary","arguments":{"text":"週五完成報告"}}`。同步回應先檢查協議錯誤及 `isError`，再驗證 `structuredContent` 或 `content`。呼叫時會重新驗權，回應遺失勿盲目重送，新的工具呼叫可能建立另一件工作。
3. 雙方協商 `io.modelcontextprotocol/tasks` 後保存 `taskId`，用 `tasks/get` 追蹤。遇到 `input_required` 時依 `inputRequests` 的原鍵用 `tasks/update` 提交 `inputResponses`。取消用 `tasks/cancel`，完成從 `result` 讀工具結果。[SDK 用戶端案例](../../internal/protocol/mcp/handler_test.go)

以下用 Bash 驗證同步模式，`AGENT_TOKEN` 由 AI Agent 的機密設定注入。先執行清單請求，再確認工具名稱與輸入後才執行最後一行。回應可能是 JSON 或 SSE。

```bash
MCP_URL='https://gateway.example.invalid/corgi/mcp'
mcp_request() {
  local method=$1 params=$2
  shift 2
  jq -cn --arg method "$method" --argjson params "$params" '
    {jsonrpc:"2.0",id:1,method:$method,params:($params + {_meta:{
      "io.modelcontextprotocol/protocolVersion":"2026-07-28",
      "io.modelcontextprotocol/clientCapabilities":{},
      "io.modelcontextprotocol/clientInfo":{"name":"notes-client","version":"1"}
    }})}' |
  curl -fsSN -H "Authorization: Bearer ${AGENT_TOKEN:?請注入 Agent 憑證}" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H 'Mcp-Protocol-Version: 2026-07-28' -H "Mcp-Method: $method" "$@" --data-binary @- "$MCP_URL"
}
mcp_request tools/list '{}'
mcp_request tools/call '{"name":"notes_summary","arguments":{"text":"週五完成報告"}}' -H 'Mcp-Name: notes_summary'
```

## 排錯與撤權

| 現象 | 處理方式 |
| --- | --- |
| 400 或無效參數 | 核對版本、訊息 ID、業務 Schema、任務狀態與對話關聯。 |
| 401 | 檢查權杖效期、發行者、受眾、Key 暫停或撤銷。驗證身分後才重試。 |
| 403、404 或空清單 | 核對動作交集、主體、發布別名、Project、上游授權及啟用狀態。不要嘗試猜測其他任務 ID。 |
| 429 | 依 `Retry-After` 等待。網路中斷或 5xx 依上方去重規則處理。 |

撤權測試先保存名片 URL、工具名與測試任務 ID。用另一個消費端及不同委派使用者嘗試讀取、補件、取消，確認無法跨主體存取。再將原消費端完整設定的 `enabled` 改為 `false` 後 PUT，確認舊權杖不能探索或呼叫。另驗 Key 撤銷及[來源撤權](agent-publication.md#變更與撤權演練)，核對沒有未授權的新派工。

可執行範例見 [Python 教室後端](../../examples/stem-demo/README.md)、[Go 內嵌宿主](../../examples/embedded/README.md)、[客服護欄](../../examples/customer-assistant/README.md)、[Key 限流](../../examples/consumer-rate-limit/README.md)與[成本](../../examples/consumer-costs/README.md)。
