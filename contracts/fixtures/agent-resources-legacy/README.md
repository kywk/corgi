# Agent 資源舊版相容基線

這組合成資料是 B0 的 A1 對照組，收錄既有公司 Agent、Workspace 分配、送件快照、HTTP 節點及 MCP v1 領件的 JSON。`company_agent.harness` 保留手動輸入的文字與換行，`skills` 保留 `notes.format`、`notes.review` 等識別碼。[Fixture](baseline.json) · [需求與驗收](../../../docs/requirements/agent-resources/spec.md) · [HTTP v1](../../http-v1.md#公司-agent-目錄與-workspace-分配) · [Worker MCP v1](../../worker-mcp-v1.md#工具輸入與輸出)

| `assignment.cases` | PATCH 的 `skills` | 送件時的有效 Skill | 領件的 `skills` |
| --- | --- | --- | --- |
| `inherited` | `null` | `["notes.format", "notes.review"]` | `["notes.format", "notes.review"]` |
| `explicit_zero` | `[]` | `[]` | HTTP 與 stdio 均省略欄位 |
| `approved_subset` | `["notes.format"]` | `["notes.format"]` | `["notes.format"]` |

## 重播順序

1. 在隔離的 Project `notes-project` 建立已啟用的 Workspace `qa`。讓 Project 政策允許該 Workspace、能力 `notes.summarize`、工具 `notes.read` 與資源池 `local`，並設定 `max_concurrency: 1` 與背景 `整理團隊筆記`。以 `company_agent` 建立目錄項目，再用 `assignment.put` 建立分配並啟用委派。
2. 依表列順序 PATCH 同一分配，回應的 `customization.skills` 應保留各自的 `null`、`[]` 或子集。完成 `approved_subset` 後，分配回應應符合 `assignment.at_submit`。以 `task.submit` 送件後，`gateway_tasks.agent_snapshot` 應保存 Agent revision 1、分配 revision 4、政策版本 1，以及當時的 Harness、領域指示和 `notes.format`。修訂版號以全新目錄與分配、政策未曾更新為前提。
3. 套用 `task.after_submit` 的兩筆 PATCH，再領取原任務。原快照和領件內容仍應符合 `task.agent_snapshot`。用新冪等鍵送件會使用兩段更新後的文字，快照的 `skills` 為 `[]`。
4. 以 `node.provision` 核發 `worker/self_managed/external` 節點，報到時宣告 `notes.summarize`。`node.registration` 與 `node.claim` 是 HTTP 回應本文，`stdio.check_in` 與 `stdio.claim` 是對應工具的 `structuredContent`。依 Worker MCP v1 設定轉接器，為 `notes.read` 加上本機工具定義與回呼綁定。HTTP 領件含 `lease_version`、`user_id` 和工具 ID 陣列。stdio 輸出採公開欄位與本機工具 schema，`content[0].text` 帶同一份 JSON。兩種領件各用不同冪等鍵在修改前送件，並以當次產生的任務 ID、attempt ID 與租約時間比對。

## 重跑斷言

從儲存庫根目錄以 Go 1.23.12 執行。fixture 測試使用 Gateway 與 runtime 的 Go 型別驗證 JSON，另比對 HTTP 與 stdio 樣本的欄位。不需服務或資料庫。

```sh
GOTOOLCHAIN=local go test ./contracts/fixtures/agent-resources-legacy -run '^TestAgentResourcesLegacy$' -count=1 -v
```

既有 runtime 和 stdio 斷言可驗證 Worker 讀取快照及 MCP 領件封包。

```sh
GOTOOLCHAIN=local go test ./runtime ./cmd/worker-mcp \
  -run '^(TestChatWorkerRequiresSnapshotAndCurrentToolAuthorization|TestStdioOneAttemptAndLostResponses)$' -count=1 -v
```

已設定隔離測試資料庫的 `GATEWAY_TEST_DATABASE_URL` 時，可重跑既有 Gateway 分配解析及快照測試。

```sh
GOTOOLCHAIN=local go test ./internal/gateway \
  -run '^(TestPostgresCompanyAgentResolution|TestPostgresCompanyTaskSnapshotAndCharges)$' -count=1 -v
```
