# 消費端串接指南

新服務先讀[專案與 SDK 設定](new-project.md)。首次改接子專案，請從[同版 SDK 安裝與改接清單](subproject-consumer.md)開始。直接呼叫 API 時以[完整 OpenAPI](../../contracts/openapi-v1.json)及[消費端註冊 OpenAPI](../../contracts/openapi-consumer-registration.json)為準。

本頁說明現行介面。Manifest、申請與配給範例另見[消費端設定與使用指南](consumer-registration.md)與[三語範例](../../examples/consumer-registration/README.md)。

先向[發布管理者](agent-publication.md)取得 Gateway 公開基底、專案正式 ID 或 Slug、需求名稱、已啟用的配給版本、名片與 MCP 網址、工具名、輸入輸出 Schema、範例及保存期限。瀏覽器只連產品後端，AI Agent 使用獨立憑證。

| 用途 | 身分與入口 |
| --- | --- |
| Corgi SDK | Workspace API Key、Gateway 位址及 Manifest 或具探索權限的專案清單。各專案獨立握手，不能用 OAuth 或單次權杖覆寫 |
| 獨立標準 A2A | 完整名片或 HTTP+JSON URL，使用服務或委派權杖。無 Corgi 握手及背景狀態管理。呼叫 Corgi 時 URL 仍須含專案 |
| 管理 SDK 或後臺 | 具名管理會話與對應動作、範圍。另行引入 admin 模組，消費端憑證無管理權限 |

## 配置共用身分

同一服務的 CI 與執行程序共用 Access Client 時，請管理者先按[核發範例](../../examples/embedded/README.md#治理驗收資料)建立 Project 權限上限，再分別核發不同用途的 Key。握手回應的 projects[].accessClient 來自憑證，拒絕項目不提供身分。Java 管理模組的 CreateKeyRequest、ApiKey、KeyRequest 建構子最後一個參數為 accessClient，傳 null 可省略。以 replacesLineageId 提出替換申請會沿用原身分。輪替保留身分與譜系，獨立核發的另一把 Key 無法讀取原譜系任務。新增權限要先調整 Client 上限，再設定個別 Key。若收到 409，重讀清單的 revision 並確認差異。403 時核對動作與目標，404 時核對 Workspace、Project 與身分的可見範圍。不要刪去 accessClient 重試，以免建立另一個身分。

## 三語 SDK 連線

在服務啟動時建立長期共用的 Client，結束時關閉。以下 `client` 為連線結果，`p` 為選定的專案。完整初始化、錯誤與清理範例見各語言 README。

| SDK | 建立連線 | 本機選擇與目標 | 動態加入或重新驗權 |
| --- | --- | --- | --- |
| [Go](../../sdks/go/README.md) | `corgi.Connect(ctx, options)` | `client.Project("notes")`、`p.Agent("notes-summary")` | `client.Projects().Open(ctx, "reports")` |
| [Java](../../sdks/java/README.md) | `Corgi.connect(options)` | `client.project("notes")`、`p.agent("notes-summary")` | `client.projects().open("reports")` |
| [Node.js](../../sdks/node/README.md) | `Corgi.connect({ endpoint, apiKey, projects: ["notes"] })` | `client.project("notes")`、`p.agent("notes-summary")` | `client.projects.open("reports")` |

1. 連線立即回傳。每個專案背景各送一次 `POST /v1/handshake`，例如 `{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"ref":"notes","manifestVersion":"1.0","source":"discover"}]}`。HTTP 200 仍要按 `index` 檢查 `projects` 與 `errors`。只有通過的專案才以回傳的正式 ID 查 `GET /v1/projects/{project}/availability`。`GET /v1/projects` 只列可選專案。多專案一定要明選，其他專案慢或拒絕時，已就緒的專案仍能服務。
2. 使用 Manifest 需求名稱選取 Agent，檢查個別配給狀態。缺少 bindingId 或 bindingRevision 時不能送件。只有發布別名、名片、已核准申請或可見專案都不足以執行。Group 與 Agent 使用相同入口。
3. 原生送件使用 `messages:send`，串流使用 `messages:stream`。SDK 自動擷取這次送件的配給版本。待補件時保留原 Client，帶入原 taskId 與 contextId，補件使用新的 messageId。重連後不猜測舊任務版本。
4. 固定 messageId 的一般送件遇暫時網路錯誤、429 或 502–504，初次後最多重試 3 次。保持原身分、專案、配給版本、Context 與完整訊息，遵守 Retry-After。串流、撤銷、版本衝突與管理寫入不自動重送。停用時既有任務的讀取、訂閱、取消及下載仍由 Gateway 驗權。

一般專案請保存正式專案 ID、需求名及 taskId。沿用送件時的 Agent，Go 用 `GetTask(ctx, taskID)`、`CancelTask(ctx, taskID)`，Java 和 Node.js 用 `getTask(taskId)`、`cancelTask(taskId)`。三語專案模式均走[原生任務路徑](../../contracts/http-v1.md#一般專案原生任務)，回傳原生狀態。查詢需 read，取消需 cancel。收到 cancelling 時繼續查回，已完成則採伺服器終態。403 核對現權，404 task_not_found 核對原身分與需求，保留 traceId，不猜別名或重送新件。串流取得 output 時依業務政策處理，metadata_only 交付後再查只剩任務資訊。

獨立外部 A2A 依對方服務契約運作。透過標準 A2A 或 MCP 呼叫 Corgi 時，管理者必須為該 Access Client、Project 與發布別名指定唯一有效預設配給。OAuth 仍受 scope、主體和原 Project 限制。

## 授權與身分

以 `P=/v1/admin/workspaces/notes/projects/{正式ID}` 為例。具 `key.issue` 的管理者用 `GET P/consumers` 查詢獨立 OAuth 綁定，`PUT P/consumers/{consumer_id}` 完整取代一筆設定。`targets` 填發布別名。`discover` 用於探索、`invoke` 送件、`read` 查詢、`resume` 續行、`cancel` 取消，按需授予。下例為 OAuth 服務 `notes-web` 的完整操作權限。

```json
{
  "issuer":"https://idp.example","client_id":"notes-web","enabled":true,
  "actions":["discover","invoke","read","resume","cancel"],"targets":["notes-summary"]
}
```

- **OAuth**　Gateway 設定 `GATEWAY_OAUTH_CONFIG` 的 `issuer`、`audience` 和 `jwks`，使用企業 IdP 核發的 RS256 存取權杖。服務用 `client_credentials`，`sub=client_id`。委派用 `authorization_code`，`sub` 須為不同於 client 的使用者。權杖 `scope` 為空格分隔的動作，取管理授權交集。另以不同 `consumer_id` 和 `client_id` 登錄 AI Agent。金鑰輪替、必要 claims 見[消費端身分契約](../../contracts/agent-consumers.md)。
- **Workspace API Key**　依[治理操作](consumer-key-governance.md)核發並指定逐專案 `grants`，後端保管一次性 `token`。輪替保留原譜系與各專案的任務歸屬。Key 授權只從 Workspace 管理。PATCH 省略 `grants` 保留原值，空陣列撤回全部授權。Go 傳入指向空切片的指標，Node.js 傳 `[]`。Java 的 `UpdateKeyRequest` 要求提供的清單至少啟用一列，全數撤權請依 [Java 管理說明](../../sdks/java/README.md) 使用管理 API。
- **宿主授權**　每次請求使用 `Authorization: Bearer <憑證>`。Key 和 OAuth 服務權杖代表服務。產品必須持久綁定租戶、登入者、Workspace、正式 Project ID、操作、別名、對話及任務，查詢、下載、補件和取消前重驗歸屬。委派時 Gateway 另依已驗證的發行者與使用者隔離。勿把憑證、完整歷史或下載網址回傳瀏覽器。

### 管理端領取與交接

管理操作使用具名身分。以 `W=/v1/admin/workspaces/{workspace}` 為基底，每次寫入帶最新 `revision`，409 時重讀並核對差異。

- 正式環境由第二人核准後，原申請人用申請單 ID 呼叫 `POST W/key-requests/{request_id}/issue`。Go 使用 `IssueKeyRequest`，Java、Node.js 使用 `issueKeyRequest`。201 只回傳一次 `{key,token}`，重複領取回 409。
- 負責人交接用譜系 ID 呼叫 `POST W/api-keys/{lineage}/claim`，可附 `owningTeam`。Go 使用 `ClaimKey`，Java、Node.js 使用 `claimKey`。200 回傳更新後的 Key，沒有 token。
- 僅有 `settings.read` 時，Key 清單的列 ID 只供顯示，不能用來接手或輪替。依[唯讀欄位](../../contracts/http-v1.md#管理清單的唯讀欄位)判讀，勿將空的動作和目標陣列寫回。

A2A HTTP 錯誤若同時含數字狀態及多筆 `error.details`，三語 SDK 依首個 Gateway 原因判斷失效範圍。`target_disabled` 只影響該專案的指定目標，`project_suspended` 只影響該專案。一般任務 404 不會停用目標。

## Web 後端用 HTTP+JSON

以下使用 Bash、curl、jq。由後端安全注入 `ACCESS_TOKEN`（原始存取權杖或 Key）。`CARD_URL` 換成管理者交付的完整網址，僅信任已核准的 HTTPS 目的地，不跟隨轉址。此範例以 `notes-summary` 的 `text` 輸入及 `summary` 輸出為準，測試前確認有 `discover`、`invoke` 和 `read`。

```bash
set -euo pipefail
: "${ACCESS_TOKEN:?請先注入消費端憑證}"
CARD_URL='https://gateway.example.invalid/corgi/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/notes-summary/.well-known/agent-card.json'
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

已配置可信 HTTP 基底時可直接指定 `http_base`，省去讀名片步驟。OAuth 直接使用交付的名片。持 Workspace API Key 需要分頁探索時可用 `GET /v1/projects/{project}/agents`，讀 `items[].card_url`，將 `next_cursor` 編碼為下一頁的 `cursor`。[目錄契約](../../contracts/http-v1.md#消費端)

- **立即回傳或等待**　送件讀 `task.id`，查詢直接回 Task。省略 `configuration` 會等待中斷、終態或等待逾時。HTTP 成功後都要判斷 `status.state`。`TASK_STATE_SUBMITTED` 或 `TASK_STATE_WORKING` 時退避重查。已知任務 ID 就查詢原任務。
- **斷線及去重**　先保存每次業務操作的 `messageId` 及本文。送件回應遺失時用同一專案、主體、別名及原本文重送。新操作換新 ID。不可用同一 ID 修改業務內容，也別因結果未知就另送新工作。
- **補件與授權**　`TASK_STATE_INPUT_REQUIRED` 時沿用原任務和對話，使用新訊息 ID 與單一 `data` Part。下例處理上次查詢的 `task`，仍在執行時先重新查詢並更新變數。補件分支僅供支援補件且接受 `text` 的發布。`TASK_STATE_AUTH_REQUIRED` 時先循外部授權流程完成授權，以同一主體續行，勿把權杖放入訊息。終態不能重開，多輪追問僅保留 `contextId`。
- **串流與取消**　確認名片支援串流才用 `POST /message:stream`，接受 `text/event-stream`。斷線先查最新狀態，尚未終止才 `POST /tasks/{id}:subscribe`。需要取消時執行 `agent_json --data '{}' "$http_base/tasks/$task_id:cancel"`，繼續追到終態。等待逾時與斷線都不會自行取消。
- **終態與成果**　`TASK_STATE_FAILED`、`TASK_STATE_REJECTED`、`TASK_STATE_CANCELED` 皆停止輪詢。`TASK_STATE_COMPLETED` 後核對 `artifacts[].parts[]`、數量及 Schema。只取核准的 `data`、文字或檔案。大檔使用原 Bearer，在期限內向同源、同部署前綴的 `/artifacts/download?project={正式ID}&task=…&artifact=…&part=…&expires=…&sig=…` 下載。確認只有一個 `project` 且符合原正式 ID，保留完整簽章網址，不重組、不轉址。依保存政策及時處理結果，清除後不可假定能重讀。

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

**使用工具**　將支援 `2026-07-28` 的 MCP SDK 設為 Streamable HTTP，連 `https://gateway.example.invalid/corgi/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/mcp`，每次附上消費端 Bearer。OAuth 部署可從 `WWW-Authenticate` 的 `resource_metadata` 找到授權伺服器。由 SDK 處理協議版本與能力協商，依序執行下列操作。

1. `tools/list` 核對工具名、`inputSchema` 與 `outputSchema`。未協商 Tasks 時不會列出需補件的工具。
2. `tools/call` 傳入 `{"name":"notes_summary","arguments":{"text":"週五完成報告"}}`。同步回應先檢查協議錯誤及 `isError`，再驗證 `structuredContent` 或 `content`。呼叫時會重新驗權，回應遺失勿盲目重送，新的工具呼叫可能建立另一件工作。
3. 雙方協商 `io.modelcontextprotocol/tasks` 後保存 `taskId`，用 `tasks/get` 追蹤。遇到 `input_required` 時依 `inputRequests` 的原鍵用 `tasks/update` 提交 `inputResponses`。取消用 `tasks/cancel`，完成從 `result` 讀工具結果。[SDK 用戶端案例](../../internal/protocol/mcp/handler_test.go)

以下用 Bash 驗證同步模式，`AGENT_TOKEN` 由 AI Agent 的機密設定注入。先執行清單請求，再確認工具名稱與輸入後才執行最後一行。回應可能是 JSON 或 SSE。

```bash
MCP_URL='https://gateway.example.invalid/corgi/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/mcp'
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
| 401 | OAuth 檢查效期、發行者與受眾。Corgi 共用 Key 失效會停用整個 Client，關閉後以有效 Key 重新連線。 |
| 握手項目或 404 `project_inaccessible` | 該專案 `UNAUTHORIZED`，檢查 Slug、Workspace 和授權後重新加入。 |
| 403 `project_suspended` 或 `target_disabled` | 立即停止該專案或該目標的新工作，等待新快照。勿轉送同名別名。 |
| 403 `action_denied`、404 `target_inaccessible` 或空目錄 | 核對動作及目標授權。一般任務 404 或預算拒絕不代表停用。 |
| 429 | 依 `Retry-After` 等待。網路中斷或 5xx 依上方去重規則處理。 |

撤權測試先保存名片 URL、工具名與測試任務 ID。用另一個消費端及不同委派使用者嘗試讀取、補件、取消，確認無法跨主體存取。再將 OAuth 綁定完整設定的 `enabled` 改為 `false` 後 PUT，確認舊權杖不能探索或呼叫。另以同一 Key 在兩個專案呼叫同名目標，確認不能跨專案取件。先撤一列授權，驗證另一專案可用，再驗 Key 撤銷及[來源撤權](agent-publication.md#變更與撤權演練)，核對沒有未授權的新派工。

可執行範例見 [Python 教室後端](../../examples/stem-demo/README.md)、[Go 內嵌宿主](../../examples/embedded/README.md)、[客服護欄](../../examples/customer-assistant/README.md)、[Key 限流](../../examples/consumer-rate-limit/README.md)與[成本](../../examples/consumer-costs/README.md)。

## CR40 執行個體觀測

串接 [Availability 心跳](../requirements/consumer-registration/heartbeat.md)時，每個程序可產生一個隨機 UUID，透過 `Corgi-Instance-Id` 回報。其餘五個觀測標頭選填。省略 ID 就不建立個體紀錄。重複或格式不符的觀測標頭會收到 HTTP 400。請勿帶入主機名稱、私人路徑或機密。

具 `instance.read` 權限的具名管理會話可呼叫 `GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/access-clients/{accessClient}/instances`。每頁預設 50 筆，可用 `limit` 指定 1 至 200 筆。續頁時保持相同會話、範圍與頁大小，將 `nextCursor` 作為 `cursor` 傳回。

`onlineCount` 統計整個查詢範圍內最近成功心跳未滿 90 秒的不同 ID。`lastSeen` 只代表心跳。實際送件依建立任務時記錄的 Client、配給版本和時間判定。空清單代表沒有有效觀測，無法據此推斷 Agent 離線或禁止送件。

Gateway 預設保留觀測 24 小時，可設定 `GATEWAY_INSTANCE_RETENTION`（例如 `12h`，下限 `90s`），嵌入式服務使用 `Config.InstanceRetention`。到期即從查詢排除，每小時清理一次。

## 以母案建立待配置子案（SP1）

1. 在工作區內選母案正式 ID 或 Slug，沿用有 `discover` 的 Workspace Key。具名工作區管理員須先在母案的子專案頁對來源 Access Client 開權。母案握手的 `permissions.createSubproject` 反映當下權限，預設關閉。每次請求重新驗權。
2. 對 `/v1/projects/{project}/subprojects` 送 POST，帶唯一的 `Idempotency-Key`，本文只傳 `{"externalProjectId":"WS-001","name":"結帳流程測試"}`。外部 ID 在母案內區分大小寫，須符合 `[A-Za-z0-9_.-]{1,128}`，名稱最多 256 個 UTF-8 位元組。新建回 201，同一可見子案重送回 200。逾時後保留原鍵與內容。
3. 同路徑 GET 加 `?externalProjectId=WS-001` 精確找回，或用 `status=PENDING_CONFIGURATION` 列出待配置案。每頁預設 50、最多 100，翻頁保留條件與身分並帶入回傳游標。詳情用 GET 加上 `/{childId}`。Go 精確查無結果回 `project_inaccessible`，Java 回 `Optional.empty()`，Node.js 回 `undefined`。
4. 401 檢查憑證，403 檢查開權。404 不揭露錯母案、失權或不存在的差別。409 依錯誤碼檢查冪等鍵、同 ID 異名、狀態或額度，勿盲目重送。每母案預設 100 個未封存子案，每來源 Client 跨母案與 Key 最近 60 秒最多新增 10 個。429 按 `Retry-After` 秒數等候後沿用原鍵重試。

關閉建立權仍能查詢已授權子案。撤回母案存取會中斷衍生存取，單案明拒同時阻擋衍生及獨立存取。建立與列舉都不會啟動心跳。

## 使用同一把母案 Key 執行多個子案（SP2）

若母案需求引用 `team.summary`，管理員可將 slug 為 `summary` 的已發布 Skill 套件透過子案專案例外掛載給當地 Agent。套件文字須與母案核准內容逐位元組相同，已宣告的版本標籤也須相符。預覽若列出 `dependency_unavailable`，請核對母案技能狀態、命名空間引用權、當地套件與 Agent 適用範圍，再重新預覽。Go、Java 與 Node.js 仍只在母案送出 Manifest。

1. 在同一工作區為來源保留母案 `discover`、`invoke` 與所需目標權限。管理員為每案選擇當地 Agent 發布版本，預覽後明確核准與啟用。兩案可將同一需求配給不同供應商。只啟用 writer 時，兩案都會顯示 `PARTIALLY_AVAILABLE`。
2. 以不同外部 ID 在同一 Client 取得兩個參照。Go 使用 `NewSubprojectClient` 的 `Open(ctx, id)`，Java 使用 `project.openSubproject(id)`，Node.js 使用 `parent.subprojectRef(id)` 再呼叫 `open()`。依需求名稱呼叫 writer，SDK 會帶入該案的正式 ID 和配給版本。子案只做 discover 握手，不傳 Manifest。
3. 使用狀態查詢確認各項可用性。預設約每 10 秒更新，主動 refresh 會與進行中的更新共用請求。304 不延長證據。未配給的 reviewer 回 `agent_not_configured`，等待重新核准後再更新狀態，不自動重送或改送母案。失權時丟棄快照。

   已啟用的配給遇到供應商心跳過期時，若授權、模型及資源仍有效，配給會保留原版本與啟用狀態。若因此全案都無法接件或排隊，子案回報 `UNAVAILABLE`，受影響的需求標示 `dependency_unavailable`。此時直接送件或串流可能收到 403 `policy_denied`，請先重新查詢狀態，勿自動重送。等狀態更新並確認目標的 `available=true` 後再送新件。只要配給未變，就沿用原本的 `bindingId` 和 `bindingRevision`，無須重新申請。

4. 使用完畢以 Go `defer child.Close()`、Java try-with-resources 或 Node.js `finally` 中的 `close()` 釋放。最後一個參照釋放後停止該案心跳，伺服器仍保留配給。

可用[三語實例](../../examples/subproject/README.md)核對同一筆結果，詳見 [HTTP v1](../../contracts/http-v1.md)。

## 批查、更名與封存子案（SP3）

同一工作區沿用 Workspace Key、HTTP v1 和握手 1.0。以下以母案 Slug `testing` 為例，`{childId}` 要換成摘要的正式 `id`。

1. 送 `POST /v1/projects/testing/subprojects/status-query`，本文為 `{"externalProjectIds":["WS-001","hidden","WS-001"]}`。一次 1–100 筆，不會啟動心跳。即使 HTTP 200 也要逐列讀取 `results`。依零起算 `index` 對回原輸入，重複 ID 保留。成功取 `subproject` 摘要，不可見項僅有 `error.code=project_inaccessible` 與訊息。
2. 更名與封存權預設關閉。建立者確認 `permissions.rename` 後，送 `PATCH /v1/projects/testing/subprojects/{childId}`，本文為 `{"name":"更名","revision":1}`。使用剛讀到的子案修訂。成功回最新摘要，外部 ID 不變。
3. 確認 `permissions.archive` 及封存意圖後，送 `POST /v1/projects/testing/subprojects/{childId}/archive`，本文為 `{"reason":"完成","revision":2}`。成功回 `ARCHIVED` 摘要。封存不可逆，停止新件並保留歷史，原外部 ID 不能重用。

403 表示可見但缺操作權。404 不區分錯母案、不存在、失權或明拒。409 `revision_conflict` 或逾時後先重讀，再決定是否提交。撤回母案存取後，具獨立授權者可用正式子案 ID 直接呼叫，仍受原 Key 譜系的動作與目標上限限制。其他身分僅能使用自身核准需求與繼承需求的交集。授權與批次配置由具名管理員操作，詳見[共用正反例](../../integration/testdata/subproject/sp3.json)。

### 子案配給來源

單案配給與批次各列可選填 `accessClient`，省略時選建立者。指定其他母案來源時須有有效獨立授權，僅可配置雙方核准需求的交集。每個來源使用自己的需求版本、當地身分及配給。套用須沿用預覽的來源，授權修訂變動後須重新預覽。

封存後僅允許以 PATCH 收緊既有授權，指定 `denied=true`，並將 `independent`、`rename`、`archive` 全設為 false。這會切斷該來源的歷史讀取，不改寫既有任務或收據。

## 跨工作區移轉後繼續使用子案（SP4）

Go、Java、Node.js 都沿用原 Client、母案 Key、連線及外部 ID。HTTP v1 與握手 1.0 不變，消費端不用傳 Workspace 或 epoch，也不必建立另一個子案。移轉由具名 Workspace 管理員透過[管理 API](../../contracts/http-v1.md#跨-workspace-移轉子案sp4)辦理，消費端 Key 無移轉權。

1. 來源提出後仍可依原配置使用。目標拒絕或來源取消時維持原配置。接受後先停止使用舊配給、訂閱與對話，重新查詢權限及狀態。更名和封存權重設為關閉。
2. 沿用預設約 10 秒心跳或主動更新。以正式子案 ID 查 availability，修訂單調增加，清除失效映射、快照與 ETag，丟棄晚到的舊回應。304 不延長證據。未配給時可查不可送，收到 `agent_not_configured` 保留外部 ID 與需求名，`retryable=false`，不排隊、不改送母案、不自動重播。
3. 目標管理員由 `GET /v1/admin/workspaces/{workspace_id}/transfers` 取得 accepted 的 projectId，重新預覽、配給並啟用。確認新快照中該需求可用後再送新件。移回原工作區也須重配。原 Key 的逐鍵限制、衍生與獨立授權條件及優先明拒仍有效，目標同名 Access Client 或其他專案不會取得存取權。
4. 移轉前已接受的任務沿用原任務 ID 查詢，僅原主體仍有讀權時可讀取結果及附件。撤權後停止查詢。費用按任務接受時的工作區入帳，晚完成或收據重送都不會轉帳或重扣。見[移轉與對帳範例](../../integration/testdata/subproject/sp4.json)。

## 本機驗收單案生命週期（SP5）

依[整合環境](../../integration/README.md)準備空庫範本。設 `CORGI_TEST_LIVE_SDK=1` 後執行 `go test -count=1 -v ./integration -run '^TestSubprojectLiveLifecycle$'`。測試依序啟動三語程序，控制端負責兩端管理操作。以兩筆不同的任務 ID 核對執行結果和各期收據。修訂變更可觸發重新握手，請保留原參照，勿重送已受理的任務。

[三語單案範例](../../examples/subproject/README.md)提供選用的 `CORGI_SP5_LIVE=1` 驗收流程。封存後，原連線停止送件。範例使用原端點、正式子案 ID 和原 Key 讀取 writer 的 A2A 任務，逐筆核對 ID。管理員明拒該身分後，兩次歷史查詢都應回 404，請勿以另一個身分重試。此旗標只供範例使用，SDK 呼叫方式、預設值和錯誤處理維持不變。

## 任務成功費達上限時（SP6）

原有送件方式、母案 Key、連線與預設重試設定不變。原生送件收到 409 `task_budget_exhausted` 時，請由管理員核對持有區、來源 Key 譜系、母案池與子案額度。403 `task_price_unavailable` 表示缺價或費用無法與硬上限比較。A2A HTTP 以 403 和相同的 reason 表示這兩項拒絕。SDK 不自動重試這兩種拒絕，也不會停用連線。不要切換到其他專案或 Key 規避限制。

管理程序以獨立會話讀取[任務成功費預算](../../contracts/http-v1.md#任務成功費預算與彙總)。Go 使用 GetTaskBudget／PutTaskBudget，Java 與 Node.js 使用 getTaskBudget／putTaskBudget。依 [Go](../../sdks/go/README.md)、[Java](../../sdks/java/README.md) 或 [Node.js](../../sdks/node/README.md) 的管理範例取回 version 後再設定上限。版本衝突要重讀最新設定並重新確認。實際金額皆為最小貨幣單位字串。

母案池已含自身和所有子案，子案移轉後仍沿用原池。報表以接受時點計入 UTC 期間。完成前看 reserved_minor，完成後看 settled_minor。各層會呈現同一筆任務，不能跨層相加。歷史期間所示狀態按現行門檻推算。狀態 unpriced 時，請先核對費率與幣別。

## 子案任務查詢、取消與執行證據（SP7）

沿用 HTTP v1、握手 1.0 與母案 Key。請同批更新 [Go](../../sdks/go/README.md)、[Java](../../sdks/java/README.md) 或 [Node.js](../../sdks/node/README.md) SDK。以下示範子案操作，完整欄位及狀態見 [HTTP v1](../../contracts/http-v1.md#子案原生任務sp7)。

### 送件後保存什麼

保存母案參照、外部 ID、需求名、messageId、taskId 和業務請求的對應關係。已有 taskId 時，重啟後重新開啟子案，用原需求名查詢。即使當地發布名是 alternate，呼叫仍傳 writer。沒有收到 taskId 而需要確認送件結果時，沿用原 messageId 和完全相同的請求。不要改發新 ID 或猜測發布別名。

| 目的 | Go（第一個參數為 ctx） | Java、Node.js | 必要動作 |
| --- | --- | --- | --- |
| 查詢 | GetTask | getTask | read |
| 取消 | CancelTask | cancelTask | cancel |
| 回填 | SubmitToolResult | submitToolResult | resume |
| 查核完成回條 | VerifyReceipt | verifyReceipt | read |
| 查載入清單 | GetTaskResources | getTaskResources | read |

上述方法依序傳需求名與 taskId，回填及查核另傳結果或完整回條。Node.js 使用 await。三語[獨立程序驗收](../../integration/sp71_tasks_test.go)示範在程序啟動前已完成的任務。

非串流 Invoke 立即回當下狀態。新件常為 queued，完成後重放可能直接得到 completed。已終態再取消回原狀態，cancelling 仍需查詢確認。缺 read 不回傳輸出或回條。即使有讀權，原生 output 仍限可交付的單一文字或資料 part，且受保留政策限制。檔案與多段內容走既有 artifact 介面。

### 由消費端執行工具

預設不宣告工具。需要工具時，在受管任務的初次送件傳入 `consumerTools`，例如 `[{"name":"lookup","execution":"consumer"}]`。使用可提出請求的[自訂 Worker](../../runtime/README.md)。Gateway 將宣告與該筆已核准配給綁定，拒絕未宣告的呼叫。它不會將消費端的名稱當作節點工具或核發額外權限。

1. 收到 input_required 且附 toolCall，先核對工具名稱、參數、業務權限與使用者同意範圍。缺少 toolCall 時依既有輸入流程處理。
2. 以子案、taskId、toolCallId 去重，自行執行並保存稽核。提交 `{"toolCallId":"lookup-1","messageId":"reply-1","status":"completed","output":{"found":true}}`，失敗用 failed。回填僅代表消費端陳述。
3. 逾時只可原樣重送同一份結果。收到 queued 後繼續查詢。下一個呼叫使用新 ID。禁止在參數、結果及稽核中夾帶帳密。

### 查核結果與技能

成功完成且能證實執行時，Task 才有 executionReceipt。請原樣提交，保留時間精度。Gateway 比對 nodeId、attemptId、leaseVersion、taskId、結果摘要與期限。回條有效期自完成起 24 小時，重新查詢不會展延。只有查核回 true，且 resultDigest 和所持 answer 原始位元組的 SHA-256 相符時才採認。重新序列化 JSON 可能改變摘要，缺原始證據時不要標成已核驗。沒有秘密交付通道，帳密留在消費端受管環境。

Manifest 維持單一正文。請管理員先發布固定版本的 Skill 套件，核准子案當地配置並在節點安裝。用載入清單比對預期的技能名稱、版本、manifestSha256 及每個相對路徑與檔案摘要。缺少預期技能時不能採認，載入成功也不代表任務完成。參見[測試 Key、核准與節點範例](../../examples/subproject/README.md)。

### 拒絕後的處理

| HTTP | error.code | 處理 |
| --- | --- | --- |
| 403 | project_inaccessible、task_action_denied | 停止操作，核對當前專案與動作權限。此處為新任務路徑，既有歷史路徑仍可能回 404 |
| 404 | task_not_found | 檢查原身分、子案、需求名與 taskId，不改用其他 Key 探查 |
| 409 | task_binding_changed、task_project_transferred | 停止追蹤並人工對帳，禁止沿新配給重送舊任務 |
| 403、409 | tool_not_allowed、tool_result_conflict | 核對宣告及等待中的呼叫，避免再次執行工具 |
| 403、410 | receipt_invalid、receipt_expired | 不採認執行證據 |
| 409 | resource_load_unverified、resource_digest_mismatch | 前者待 Worker 回報後再查，後者停止使用並核對部署版本 |

錯誤保留 traceId，勿自動重試副作用。原生送件的預算錯誤另見[SP6](#任務成功費達上限時sp6)。
