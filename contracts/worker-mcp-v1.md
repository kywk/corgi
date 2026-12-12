# Corgi 外部 Worker MCP v1 契約

本契約定義外部 Agent 領取一件任務的介面。Agent 透過 stdio 呼叫本機轉接器，轉接器以節點身分主動連 Gateway。轉接器持有 node token、lease_version、工具憑證與結果端點。Agent 使用自己的模型。管理者須依[節點契約](agent-nodes-v1.md#gateway-配置與報到)核發 `worker/self_managed/external` 身分與允許的 Project、Workspace。轉接器執行領域工具時沿用[既有工具授權與 MCP](mcp.md#探索與呼叫)。

Agent 資源能力由 `corgi_worker_check_in` 宣告。領件的 `agent_resources` 使用 v2 manifest，宿主以 `corgi_worker_resources_loaded` 回報當前 attempt 的載入結果。套件附件由轉接器依活躍租約取用。相關欄位見 [Agent 資源 runtime v2](agent-resource-runtime-v2.md)。

需新執行保證的任務可在現有工具協商[資源政策 manifest v2](#資源政策-manifest-v2)。

## 傳輸與本機設定

首版傳輸以 MCP `2025-11-25` 的 stdio、初始化及工具介面為基準。`initialize`／`notifications/initialized` 協商傳輸，`tools/list` 列出下列工具，`tools/call` 執行。此處的 `contract_version: 1` 是 Corgi 工具介面版號。Codex、Pi、Claude Code 的接線結果依 A4 分別驗證。[MCP stdio](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#stdio) · [MCP 初始化](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle)

轉接器沿用[節點設定 v1](agent-nodes-v1.md#節點設定-v1)，固定 `kind: "worker"`、`model_route: "external"`、`capacity: 1`。`projects` 只設核發的 Project，按需配置 `tools`、`tool_urls` 或 `mcp`，並配置 `result_url`。模型設定由 Agent 宿主自行管理。`state_dir` 為部署者指定、由轉接器獨占的本機狀態目錄，用於保存租約對帳、工具執行與 finish 重送所需的紀錄。節點憑證以 `GATEWAY_NODE_TOKEN` 注入轉接器程序。每個轉接器程序只服務一個本機互動工作階段。

以下為 `POST /v1/admin/nodes` 的核發範例。平台需建立 `model_route: "external"` 的公司 Agent 並分配到 `notes-project` 的 `qa`。Project 政策須允許該 Agent 的能力及工具。消費端以公司 Agent ID 提交工作。[Agent 配置與分配](http-v1.md#公司-agent-目錄與-project-agent)

```json
{"id":"notes-agent","name":"Notes agent","kind":"worker","mode":"self_managed","model_route":"external","capacity":1,"pool_id":"local","projects":[{"workspace_id":"ws-notes","project_id":"pr-notes"}]}
```

## 工具輸入與輸出

所有 `arguments` 都是 JSON 物件，表列欄位以外一律拒絕。`attempt_id`、`call_id`、`tool_id` 採用 [v1 識別碼格式](http-v1.md#通用格式與身分)。成功結果以 `isError: false`、`structuredContent` 的 JSON 物件及同一份 JSON 的文字內容回傳。[MCP 工具協定](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)

| `tools/call` 的 `name` | `arguments` | 成功時的 `structuredContent` |
| --- | --- | --- |
| `corgi_worker_check_in` | `{}` | `{"status":"ready","node_id":"notes-agent","contract_version":1}` |
| `corgi_worker_claim` | `{}` | `{"status":"empty"}`，或 `{"status":"assigned","assignment":{…}}`。 |
| `corgi_worker_status` | 必填 `attempt_id` | `attempt_id`、`status`。`running` 與 `cancelling` 皆附 `expires_at`，後者另帶 `reason_code`。終態為 `succeeded`、`failed`、`cancelled`。 |
| `corgi_worker_call_tool` | 必填 `attempt_id`、`call_id`、`tool_id`、`arguments`（領域工具的 JSON 物件） | `{"output":…}`，`output` 為領域工具的 JSON 結果。 |
| `corgi_worker_finish` | 必填 `attempt_id`、`status`。`succeeded` 須附 `output`（字串），`failed`、`cancelled` 省略 `output`。 | `{"attempt_id":"attempt-1","status":"succeeded"}`，`status` 為 Gateway 接受的終態。 |

工作 Assignment 提供 `task_id`、`attempt_id`、`expires_at`、`project_id`、`workspace_id`、`capability`、`input`、`background`、`tools`，另可有 `output_required`、`agent_id`、`resume_input`、`prior_result_ref`。公司 Agent 的工作會帶入快照中的非空 `harness`、`domain_instructions` 和 `skills`。`input` 與 `resume_input` 為 JSON 值，`expires_at` 為 UTC RFC 3339。`tools` 僅包含任務快照內已有本機綁定的工具，每筆為 `tool_id`、`description`、`input_schema`（領域工具的 JSON Schema）。空工具清單為 `[]`。Project、Workspace、使用者、端點及 lease_version 由轉接器使用 Gateway 的原始 Assignment 與部署綁定。`attempt_id` 只供比對該工作階段的 assignment。

發布任務在領件與續租時帶有 `output_required: true`。成功時，`output` 字串的內容必須是一個完整的 JSON 值，最多 32,768 個 UTF-8 位元組。例如 `{"attempt_id":"attempt-1","status":"succeeded","output":"{\"count\":2}"}`。轉接器拒絕無效 JSON，並允許在有效租約內更正後提交。

領件成功的 `structuredContent` 範例。

```json
{
  "status": "assigned",
  "assignment": {
    "task_id": "task-1",
    "attempt_id": "attempt-1",
    "expires_at": "2026-11-30T05:00:30Z",
    "project_id": "notes-project",
    "workspace_id": "qa",
    "agent_id": "notes-summary",
    "capability": "notes.summarize",
    "input": {"note_id": "welcome"},
    "background": "整理團隊筆記",
    "harness": "依核准的流程摘要筆記。",
    "skills": ["notes.format"],
    "tools": [{
      "tool_id": "notes.read",
      "description": "讀取一則筆記",
      "input_schema": {
        "type": "object",
        "properties": {"note_id": {"type": "string"}},
        "required": ["note_id"],
        "additionalProperties": false
      }
    }]
  }
}
```

同一任務執行領域工具的 stdio 訊息範例，請求與回應各佔一行。

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"corgi_worker_call_tool","arguments":{"attempt_id":"attempt-1","call_id":"read-1","tool_id":"notes.read","arguments":{"note_id":"welcome"}}}}
```

```json
{"jsonrpc":"2.0","id":3,"result":{"isError":false,"structuredContent":{"output":{"text":"任務可由本機節點處理。"}},"content":[{"type":"text","text":"{\"output\":{\"text\":\"任務可由本機節點處理。\"}}"}]}}
```

提交成功的 `arguments` 範例。

```json
{"attempt_id":"attempt-1","status":"succeeded","output":"筆記摘要：本機節點可處理任務。"}
```

## 一次領件與回收

1. **報到與領件。** `check_in` 以 `register` 確認核發身分，對帳前一程序遺留的租約，並驗證 `agent.status` 為 `online` 後才開放 `claim`。重送 `check_in` 回原收據。`claim` 使用轉接器持有的固定 `request_id` 呼叫 Gateway。回應遺失時重送原 ID，成功只交付目前有效的同一 attempt。Gateway 回 204 時回 `empty` 並結束本次領件。一次工作階段只領一次，收到 `empty` 或終態後停止，重送只取得已有結果或對應狀態錯誤。
2. **續租與工具。** 轉接器依 session 的租約續期間隔續租並依本地租約期限停止工作。呼叫領域工具前以目前租約及原始使用者範圍取得 grant，核對工具及參數，沿用 callback 或 MCP 消費 grant 後執行。以 `(attempt_id, call_id)` 綁定原 `tool_id` 及正規化的 JSON 參數。相同內容重送時，在仍有授權的租約內回已知結果。內容不同回 `idempotency_conflict`。領域執行結果不明時保留收據，禁止再次消費 grant 或以新 `call_id` 重做同一動作。
3. **提交。** 轉接器核對活躍租約及工作已停止，再以原租約提交。`output_required: true` 或 `gateway_verified` 的成功任務直接將原始 `output` 字串送至 Gateway 的 `/finish`，省略 `result_ref`，跳過結果 callback。其餘成功任務依 `attempt_id` 將 `output` 保存到結果 callback。相同 attempt 與內容重送，由 callback 回原 `result_ref`，內容不同則拒絕。以原 `output` 或原 `result_ref` 和原 lease_version 重送 `/finish`，直到 Gateway 確認終態或拒絕。若 Gateway 已接受原提交，重送可取回原確認。尚未被接受的成功或失敗提交，在租約過期或取消後回 `stale_lease`。與取消競態保存的輸出仍屬舊 attempt，只有 Gateway 接受 `/finish` 時任務才發布其結果參照。完成後由原任務使用者讀取結果。
4. **取消、斷線與重啟。** 轉接器透過 `status` 回 `cancelling` 及原因，停止新工具呼叫並取消執行中操作。Gateway 斷線時暫停新工作，連線恢復以原 claim ID、租約與已保存的收據對帳。本地租約到期即停止並取消操作。持有原租約的轉接器只在本機確認 Agent 已停止執行且領域程序與資源已回收後，以 `cancelled`、`reclaimed: true` 回覆 Gateway。Agent 的 `finish(cancelled)` 表示它已停止，轉接器仍須核對其追蹤的外部動作。MCP 連線中止、程序關閉或 Gateway 租約到期本身無法證明外部動作已停止。若無法確認，保留租約回收狀態與席位。重啟先對帳舊 attempt，禁止重新執行舊工作、重複領件或提早回收。

並行的 MCP 呼叫仍須通過相同去重與租約檢查。轉接器須在開始領域操作前記錄已放行的 `call_id`，重送只對帳既有執行。續租與取消須能在領域操作進行中處理。

外部轉接器的模型使用由宿主處理。管理端以外部 attempt 列示，token 與 provider 成本維持未知。含硬上限的 Project 依受管路由資格派工，外部轉接器的 `claim` 會收到 `empty`。[模型成本與預算](http-v1.md#模型成本預算與對帳)

## 錯誤與驗收範例

未知 MCP 工具或無效 `tools/call` 封包以 JSON-RPC `-32602` 回應。已知工具的參數與執行錯誤以 `isError: true` 回應，`structuredContent` 為 `{"code":"…","retryable":false}`，並將相同 JSON 放入文字內容。`retryable: true` 允許在條件恢復後重送原內容。回應與 stderr 僅使用安全的錯誤碼與必要識別碼，省略憑證、授權標頭、配置與後端錯誤本文。

| `code` | `retryable` | 條件 |
| --- | --- | --- |
| `invalid_request` | `false` | 工具的必要欄位缺少、型別錯誤，或帶有 `lease_version`、`task_id` 等非表列參數。 |
| `invalid_state` | `false` | 報到前領件、核發身分不符，或工作階段狀態不允許該操作。 |
| `unauthenticated` | `false` | Gateway 拒絕節點憑證。 |
| `not_found` | `false` | attempt 不屬於這個工作階段或超出授權範圍。 |
| `policy_denied` | `false` | 工具未列於任務快照或本機綁定、政策撤銷，或領域後端拒絕授權。 |
| `stale_lease` | `false` | 對已取消、過期或被替換的租約操作或提交成果。 |
| `idempotency_conflict` | `false` | 重用 call ID 但改動工具或參數，或修改已提交的終態／輸出。 |
| `gateway_unavailable` | `true` | Gateway 無法確認，轉接器暫停新工作並保留原請求及收據。 |
| `result_store_unavailable` | `true` | 結果 callback 暫時無法確認，仍可在有效租約以原內容對帳。 |
| `reclaim_pending` | `true` | 轉接器尚未確認執行已停止，繼續保留席位。 |
| `tool_outcome_unknown` | `false` | 領域動作已放行但未取得可確認的結果，禁止重做同一動作。 |
| `tool_failed` | `false` | 領域工具已回報確定失敗。 |

若 `corgi_worker_call_tool` 以新的 `call_id: "delete-1"` 呼叫未授權的 `notes.delete`，回以下結果，且領域端點不執行。

```json
{"jsonrpc":"2.0","id":4,"result":{"isError":true,"structuredContent":{"code":"policy_denied","retryable":false},"content":[{"type":"text","text":"{\"code\":\"policy_denied\",\"retryable\":false}"}]}}
```

| A4 案例 | 預期結果 |
| --- | --- |
| 成功領件、領域工具與提交 | `check_in` 回 `ready`，`claim` 回 `assigned`，以 `read-1` 讀取授權筆記，`finish` 回 `succeeded`。原任務使用者可讀結果。同一完成請求重送不增加結果寫入或固定費用。 |
| 無件與越權 | 無符合任務時 `claim` 回 `empty`。僅有指定受管模型的任務或其他 Workspace 的任務也回 `empty`。修改工具、識別碼或加入跨範圍參數依上表拒絕。 |
| 取消與過期 | Gateway 取消時 `status` 回 `cancelling`。晚到且從未被接受的 `finish(succeeded)` 回 `stale_lease`，已有更新的 attempt 時也不得覆寫其結果。確認工作及資源停止後才可用原 attempt 送出 `finish(cancelled)`。 |
| 斷線與重送 | 領件回應遺失時重送原 claim，仍只有一個 attempt。結果 callback 或 finish 回應遺失時沿用原提交的 `output` 或 `result_ref`。若斷線後無法證明外部工具已停止，席位維持占用，即使租約已到期。 |

## 常駐服務與 attach 模式

`worker-mcp serve` 常駐持有節點 session 與 journal，替每個空名額領件並啟動 Agent 宿主；`worker-mcp attach` 以環境變數 `CORGI_WORKER_ATTACH` 指向的本機 socket 轉送 stdio，不持有憑證。工具名稱、參數與輸出與本契約相同：`check_in` 立即回 `ready`，`claim` 回常駐服務已領到、綁定此 socket 的 assignment（重複呼叫回原 assignment），其餘工具由常駐服務以同一租約處理。子程序結束但沒有 `finish` 時由常駐服務依證據提交 `failed` 或保留 `tool_outcome_unknown` 收據；取消時由常駐服務終止整個程序群組，確認結束後才以 `cancelled`、`reclaimed: true` 回覆，符合上節回收條件。舊的無子命令單件模式保留。session 與傳輸見 [節點 session v1](node-sessions-v1.md)。

### 外部 Manager 的 Provider session

`kind: "manager"` 且 `model_route: "external"` 的 `node.json` 可加上 `"model_provider": {"provider_id":"example-manager","token_env":"CORGI_PROVIDER_TOKEN"}`。Provider 須為 `outbound` 的 `mcp_manager`。`token_env` 指定獨立核發的 Provider 憑證環境變數，禁止列入任何宿主群組的 `env_allowlist`。保留原有的節點憑證設定。

至少有一個 `worker_pools[]` 群組須綁定相同的 `provider_id`，所有已綁定 Provider 的群組須用同一個 ID。該 ID 作為 `manager_id`。符合的群組提供去重且排序的 `models`、容量加總 `max_workers`、目前占用量 `busy_workers` 與剩餘 `free_slots`。依 Gateway 與 Provider 身分在 `state_dir` 保存模型集合和正整數 `revision`，重啟時沿用，模型集合變更才遞增。容量變更沿用原 revision。

節點與 Provider 各自連線、心跳及退避。兩者優先使用 WebSocket，可改用長輪詢。Provider 憑證撤銷時只停止 Provider session，`SIGTERM` 關閉兩條 session。Provider 收到 Gateway 的反向呼叫時，依序 `accept` 並回報 `not_sent`，不聯絡上游。[推論供應反向呼叫](node-sessions-v1.md#推論供應反向呼叫)

## 資源政策 manifest v2

stdio 使用 `contract_version:1`。宿主用 `corgi_worker_check_in` 宣告 v2 Agent 資源能力，接受的 `manifest_versions` 為 `[2]`。

```json
{
  "agent_resource_capabilities": {
    "manifest_versions": [2],
    "content_formats": ["text/plain"],
    "max_resolved_text_bytes": 131072,
    "runtime_capabilities": ["layered_load", "gateway_verified_finish"]
  }
}
```

成功收據的能力物件為客戶端、轉接器、已部署設定及 Gateway 共同支援的能力，沿用原 `ready` 結構。同一工作階段重送需使用相同參數。v2 的移除與能力下降須在 Gateway 重新驗證；報到收據不能取代逐租約部署核准。待指派任務需要 v2 時，只有同時宣告且獲核准的節點可取得 v2 assignment。[runtime 能力](agent-resource-runtime-v2.md#節點能力與強制載入)

| 工具 | v2 執行行為 |
| --- | --- |
| `corgi_worker_claim` | 仍為 `{}`。`assignment.agent_resources` 帶 v2 manifest。未宣告能力或能力不符時，需載入資源的任務維持排隊。已取消與終態的重送不下發資源本文。 |
| `corgi_worker_resources_loaded` | `{attempt_id,event_id,manifest_sha256,policy_snapshot_digest,status,error_code?}`。轉接器補原 `lease_version`，代理同一 HTTP 回報並回 B3 收據及摘要。`policy_snapshot_digest` 必填。 |
| `corgi_worker_call_tool` | 參數維持原狀。v2 有效載入收據前不放行，後續工具由原 Gateway grant 簽發及消費閘門檢查。只列目前有效交集且本機綁定的工具。 |
| `corgi_worker_finish` | 成功沿用 `{attempt_id,status:"succeeded",output}`。依 manifest 的 `result_mode`，`gateway_verified` 以原租約把候選 `output` 送 Gateway，由其執行必要步驟及發布結果；`host_reference` 僅在未要求 `output_required: true` 時使用結果 callback。回應保持 `{attempt_id,status}`。 |
| `corgi_worker_status` | 維持原始狀態形狀，以 `cancelling` 及 `reason_code` 顯示緊急封鎖，宿主確實停止及回收後才確認。 |

轉接器與宿主依 manifest 順序安裝分層指令，使用租約限定的固定資產並核對摘要。以 `loaded` 回報前停止工具呼叫及成功提交。`gateway_verified` 的候選輸出只傳 Gateway，不送宿主結果 callback。斷線時保留可對帳的請求紀錄與 lease，沿用原回收規則。

`resource_policy_load_required` 為 `retryable:true`，可於有效載入回執後重送同一操作。`resource_policy_emergency_disabled`、`resource_policy_step_failed`、`resource_policy_result_mismatch` 為 `retryable:false`。錯誤形狀沿用 `isError`、`code` 及 `retryable`，省略正文、附件、輸出與憑證。

## 版本紀錄

| 版本 | 日期 | 內容 |
| --- | --- | --- |
| 1.1.0 | 2026-12-10 | `worker-mcp serve` 新增外部 Manager 的 `model_provider`，工具介面的 `contract_version` 維持 `1`。 |
