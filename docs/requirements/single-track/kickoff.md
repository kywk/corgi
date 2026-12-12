# 單軌重建開工說明

本頁保留前期設計與驗收脈絡。現行需求見[需求索引](../README.md)，交付與重驗依[Agent Gateway 驗收表](../agent-gateway/acceptance.md)。

給派工者與執行 Agent 的進場說明。派工單位是 [ticket](tickets/README.md)；每張 ticket 只讀下列「先讀」文件，不要預先載入整個目錄或其他需求文件。PM 的接手指令見 [PM prompt](pm-prompt.md)，目前進度見[交接文件](../../handoff/single-track.md)。

## 進場前檢查

1. 工作樹放在 `~/workspace/worktrees/corgi/feature/single-track-tNN`，以整合分支 `feature/single-track` 為基準。
2. 確認 ticket 的 **Blocked by** 都已合併到整合分支，狀態為 `done`。
3. 不保留任何相容、轉移、回填或退回程式；遇到只服務舊軌的程式與測試直接刪除。
4. Schema 只改 `db/migrations/V1__baseline.sql` 中自己的分區（[分工任務](delegation.md)），不新增其他版本檔，也不在 Go 程式內執行 DDL。
5. 準備隔離的 PostgreSQL 16，設定具 `CREATEDB` 權限的 `GATEWAY_TEST_DATABASE_URL`。不得連到任何共用或正式資料庫。
6. 根目錄有 `.codegraph/` 就用 CodeGraph 查程式，否則用 `rg`。

## 各 ticket 先讀

| Ticket | 先讀 | 現有程式入口 |
| --- | --- | --- |
| 01 | [規格](spec.md)、[介面設計](interfaces.md)全文、`contracts/http-v1.md` | `contracts/openapi_test.go`、`contracts/project_workbench_rbac_test.go`、`contracts/fixtures/` |
| 02 | 介面設計「資料模型」「Flyway」、[實作計畫](implementation.md)「基線 schema 修改規則」 | `internal/gateway/gateway.go`（`migrate`）、`internal/gateway/gateway_postgres_test.go`（`newPostgresFixture`）、`internal/gateway/migrations/`、`integration/compose.yml` |
| 03 | 介面設計「授權」「路由」管理端第一、二列 | `admin_authorization.go`、`workbench_authorization.go`（`workbenchRoleActions`）、`auth.go`、`workbench_session.go` |
| 04 | 介面設計「資料模型」「路由」中 Workspace／Project 列 | `workbench_scope.go`、`workbench_backfill.go`、`projects.go`、`rudy_workspace.go` |
| 05 | [消費端治理規格](../consumer-governance/spec.md)的需求表、介面設計「刪除清單」消費端治理列 | `projects.go`、`key_*.go`、`auth.go`、`governance_settings.go`、`rate_limit.go` |
| 06 | [消費端授權](../../../contracts/agent-consumers.md)、[A2A 與 MCP](../../../contracts/a2a.md) | `protocol_service.go`、`workbench_dispatch*.go`、`workflows.go` |
| 07 | 介面設計「路由」Provider 列、規格 D8、`contracts/workbench-providers-v1.md` | `models.go`、`model_prices.go`、`workbench_providers.go`、`costs.go` |
| 08 | 介面設計「路由」Agent 與發布列、`contracts/project-workbench-publication.md` | `workspace_agents.go`、`workbench_publications.go`、`evaluation.go`、`releases.go` |
| 09 | `contracts/agent-resource-policy.md`、`contracts/agent-resource-runtime-v2.md` | `agent_resource_policy*.go`、`agent_resources_resolution.go` |
| 10 | `contracts/node-sessions-v1.md`、[對外常駐連線規格](../outbound-sessions/spec.md) | `runtime/session_manager.go`、`node_readiness.go`、`nodes.go`、`cmd/node` |
| 11 | `contracts/rudy-*.md` | `rudy_*.go`、`cmd/rudy-sandbox-worker` |
| 12 | `contracts/consumer-events-v1.md`、介面設計「事件」 | `admin_tasks.go`、`costs.go`、`audit.go`、`events.go`、`enterprise_diagnostics_*.go` |
| 13 | `ui/admin/PRODUCT.md`、`ui/admin/DESIGN.md`、01 的 fixture | `ui/admin/src/api.ts`、`scoped-client.ts`、`workbench-console.tsx`、`keys.tsx` |
| 14 | 各範例的 README、01 後的 `contracts/http-v1.md` | `examples/` |
| 15 | `integration/README.md`、實作計畫「驗收環境」 | `integration/` |
| 16 | [驗收紀錄](acceptance.md)、本目錄全部文件 | `docs/`、`AGENTS.md` |

## 任務指令範本

```text
你負責 Corgi 單軌重建 ticket NN：<標題>。工作樹 ~/workspace/worktrees/corgi/feature/single-track-tNN，分支 feature/single-track-tNN，基準 feature/single-track。
先讀：docs/requirements/single-track/tickets/NN-*.md，以及 kickoff.md「各 ticket 先讀」中 NN 那一列。不要預先載入其他需求目錄。
規則：
- 不保留任何相容、轉移、回填、退回程式與測試；只服務舊軌的一律刪除。
- schema 只改 db/migrations/V1__baseline.sql 中本 ticket 的分區；不在 Go 內執行 DDL。
- 只寫入 delegation.md 指定的範圍；需要變更共用介面時先回報 PM。
- 交付前 git merge feature/single-track，執行 go build ./... 與 go vet ./...，再跑本 ticket 範圍的測試。只做必要驗證。
- 回報寫在工作樹根目錄 pm-report.md：完成項、刪除清單、測試指令與結果、未解問題。不得包含 token、Authorization 標頭、webhook secret 或實際環境資料。
完成後更新 ticket 的 Status 與勾選框，commit 到本分支，不要合併到整合分支。
```

## Sub-agent 啟動

以 herdr-core 納管，每張 ticket 一個終端，第一個任務放在啟動參數。Claude 與 Gemini 額度有限，依工作類型分派：

| 工作 | 工具與模型 | 啟動 |
| --- | --- | --- |
| 開發（預設） | Codex `gpt-6.2-sol`，reasoning max | `hc run --bg --name st-tNN --cwd <工作樹> -- codex --no-daemon -m gpt-6.2-sol -c 'model_reasoning_effort="max"' --approve-for-me -c 'sandbox_workspace_write.network_access=true' --add-dir <repo>/.git --add-dir ~/go --add-dir ~/Library/Caches -C <工作樹> "<任務指令>"` |
| 測試、整合驗證 | OpenCode `opencode-go/muse-spark-1.3-contributor`，variant xhigh | `hc run --bg --name st-qa-<名稱> --cwd <工作樹> -- /opt/homebrew/bin/opencode run --model opencode-go/muse-spark-1.3-contributor#xhigh "<任務指令>"`（不加 `--auto`） |
| 開發備援 | Antigravity `gemini-4-hydrogen-xhigh` | `agy --model gemini-4-hydrogen-xhigh --dangerously-skip-permissions -p "<任務指令>"`（prompt 必須放最後） |
| 備援 | Claude Code `claude-sonnet-5-5` | `hc run --bg --name st-tNN --cwd <工作樹> -- claude --model claude-sonnet-5-5 --permission-mode auto "<任務指令>"` |

- `agy -p` 為非互動模式：prompt 必須放在最後一個參數，否則 `-p` 會吃掉下一個旗標。非互動模式不會出現資料夾信任對話框；完成以程序結束為準（`hc wait <t>`），worker 仍以 `hc send` 回報。
- Claude 不加 `--add-dir`：額外目錄會觸發信任對話框，PM 不代為確認。Codex 不可同時使用 `--approve-for-me` 與 `--sandbox`。
- `blocked` 狀態代表需要人工決定，PM 讀畫面後處理。派工時不要暫停 Dropbox 同步。
