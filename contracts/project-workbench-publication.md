# Project 發布、資源與試跑

Project 發布版本獨立保存。發布清冊、公司版本與分配版本各有自己的 revision。發布後可用草稿重設基準或回復歷史版。 [HTTP v1 治理](http-v1.md#配置治理與版本) · [OpenAPI](openapi-v1.json) · [調度 fixture](fixtures/single-track/dispatch.json)

## Project 發布清冊

以下 `P` 代表 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication`。Workspace 是 Project 的上層，Gateway 以完整的 `(workspace_id, project_id)` 依同一範圍的角色指派驗權，名稱及查詢參數都無法替代路徑的範圍。

目前版、歷史清單及單筆發布版開放給該範圍的 `settings.read` 或 `release.publish`。僅具 `settings.read` 時，回傳發布版號與中繼資料、直呼 Agent、Group 成員順序、策略與停用狀態，以及固定的公司／分配版號。資源掛載只回空設定，草稿識別、預檢差異與覆核資料省略。草稿與有效資源解析沿用 `release.publish`；草稿變更、預檢、覆核、發布和回復須具名。試跑另驗獨立權限。

| 方法與路徑 | 請求與回應 |
| --- | --- |
| `GET P` | 回傳目前發布版本。第一版發布前回 `404 not_found`。 |
| `GET P/drafts`、`GET P/drafts/{draft_id}` | 回傳草稿清單或單筆草稿，分頁沿用 v1。 |
| `POST P/drafts` | 送 `{base_revision,change_reason_code,settings}` 建立草稿。首次發布基準為 `0`。 |
| `PATCH P/drafts/{draft_id}` | 送 `expected_draft_version` 及至少一項 `settings`、`base_revision`、`change_reason_code`。`settings` 取代完整候選。 |
| `POST P/drafts/{draft_id}/{preflight,approve,reject,publish}` | 送 `{expected_draft_version}`。核准綁定當版預檢；發布前重算依賴並檢查覆核者的授權。 |
| `GET P/revisions`、`GET P/revisions/{revision}` | 回傳不可變版本。清單依 revision 由新到舊分頁。 |
| `POST P/revisions/{revision}/restore` | 送 `{base_revision,change_reason_code}`，從歷史版本建立回復草稿。 |
| `POST P/effective-resources` | 送 `{target:{type,id},agent_id?}`。Group 須選指定成員。回傳生效版號、資源來源、固定引用、SHA-256 與政策判定。 |

`ReleaseDraft` 與 `ReleaseRevision` 的 `target` 回傳 `workspace_id`、`project_id`。`ReleaseReview.scope` 記錄覆核者實際使用的指派範圍。`target_checks` 逐條列出 `target`、`agent_id`、`reason_code` 及適用的欄位路徑。所有清冊發布都要由提案人和編輯者以外的具名管理者核准。更新草稿或預檢依賴變動時，使用新草稿版本重新取得核准。並行發布、舊版更新及依賴變動回 `409 version_conflict`，保留草稿。欠缺當版預檢或核准、駁回與未解封鎖回 `409 invalid_state`。未認證回 `401`，角色不足及自核回 `403`，未對映或越界查詢回 `404`。

```json
{
  "direct_agent_ids": ["pw01-summary"],
  "groups": {
    "pw01-chain": {"strategy": "ordered", "agent_ids": ["pw01-summary", "pw01-backup"]},
    "pw01-balanced": {"strategy": "round_robin", "agent_ids": ["pw01-summary", "pw01-backup"], "disabled": true}
  },
  "agents": {
    "pw01-summary": {"company_revision": 3, "assignment_revision": 2},
    "pw01-backup": {"company_revision": 1, "assignment_revision": 1}
  }
}
```

`settings` 是清冊完整內容。每筆直接 Agent 與 Group 成員都須有 `agents` 的固定版本，且版本須可由同一 Project 的 Agent 配置讀取。受管 Agent 固定的公司版本與分配版本須使用同一組 `provider_id` 及 `model_id`，兩者一併寫入執行快照。Group 成員次序原樣保留。同名 `agent` 和 `group` 依 `target.type` 識別。空清冊使用 `{"direct_agent_ids":[],"groups":{},"agents":{}}` 發布。

`settings.groups[group_id].disabled` 是該 Group 的調用狀態。省略欄位時視為啟用。停用保留 Group ID、策略、成員與掛載，恢復時設為 `false` 或省略欄位。兩種操作均透過草稿、預檢、雙人覆核與發布才生效，成員和掛載仍依現有預檢規則驗證。歷史發布版與已保存的任務快照可以讀取各自原值。此欄位保存在發布 JSON。

## 正式別名發布

沿用同一份完整清冊與雙人覆核。使用正式發布時，為每個直呼 Agent 和 Group 各加一筆 `settings.aliases[]`，並在每筆 `settings.agents[id].contract` 放入該成員能履行的契約。以下是一筆 Group 別名，對應 `groups["pw01-chain"]`。

```json
{
  "target": {"type":"group","id":"pw01-chain"},
  "alias": "notes-chain",
  "tool_name": "notes_chain",
  "contract": {
    "contract_id": "summary",
    "version": 1,
    "input_schema": {"type":"object","required":["text"],"properties":{"text":{"type":"string"}}},
    "output_schema": {"type":"object","required":["summary"],"properties":{"summary":{"type":"string"}}},
    "semantics": {"capability":"summary","result":"繁體中文摘要"},
    "capabilities": {"streaming":false,"multi_turn":false,"input_required":false,"cancel":true},
    "side_effects": "none",
    "idempotency": "required",
    "timeout_seconds": 30,
    "retention": {"mode":"metadata_only"}
  }
}
```

- `alias` 在 Project 內唯一，使用 1 至 128 個小寫英數字、底線或連字號，首字限英數字。發布識別按 `agent:{id}`、`group:{id}` 區分，同名目標互不覆蓋。移除或停用後仍保留別名。工具名在 Project 內唯一，可用英數字、句點、底線與連字號，長度 1 至 128。
- 受管成員固定 `company_revision` 與 `assignment_revision`，沿用模型、政策與資源檢查。受管成員的業務承諾由具名覆核確認，`semantics.capability` 須符合公司能力及固定快照。遠端成員改用 `remote_revision` 與 `assignment_revision`，不得掛載本機資源，混合 Group 也不得設定 Group 掛載。兩類皆須有生效的 Workspace 授權及同 Project 的分配。
- 遠端登錄核准端須在 `gateway_remote_approvals.review.contract` 保存完整成員契約。預檢比對目前核准版、分配版、契約、逾時上限與不相容標記。串流另須由該版 `gateway_remote_revisions.capabilities.streaming` 證實。缺少核准契約即封鎖。
- 同 Project 的契約 ID 與版本固定唯一內容。輸入與輸出採根型別為 object 的 JSON Schema。成員與發布承諾的 ID、版本、結構、語意、副作用、冪等、逾時與保存設定須相同。四項互動能力均須明列布林值，目標只能承諾所有成員都支援的功能。保存模式為 `metadata_only`、`timed` 或 `persistent`，限時模式另填正整數 `seconds`。
- 預檢的 `publication_binding_conflict` 表示別名、工具名或契約版本衝突。`publication_member_unavailable` 表示成員授權、版本或上游核准條件不符。`contract_incompatible` 表示目標超出成員契約。`remote_resource_mount` 表示遠端路徑有 Group 掛載。發布會重驗依賴，在同一交易寫入契約、發布版及依序排列的成員，再切換生效版。
- `GET P` 有生效目標時另回 `publications[]`，按別名排序，含 `target`、`alias`、`tool_name`、`revision`、`contract` 與相對公開基底的 `card_path`、`http_path`、`jsonrpc_path`。例如 `v1/projects/{project_id}/agents/notes-chain/.well-known/agent-card.json`。保留部署前綴。此為管理目錄，限啟用且至少一位成員仍有授權並可用的目標。消費端入口另驗身分、動作與目標。
- 未填別名的受管清冊仍能發布，會停用前一版的所有正式別名。現有通用調度只列受管成員，純遠端目標使用正式目錄。別名路徑的協議處理器另行接線。

## 掛載、優先序與封鎖

`agents[agent_id]` 和 `groups[group_id]` 均接受 `resources.harness` 與 `resources.skills`。每筆掛載使用下列其一。

- 共用資源使用 `{"ref":{"resource_id":"resource-id","revision":2}}`。平台與 Project 的共用庫沿用原資源 ID、版號、政策、套件附件及租約存取方式。
- 專屬內容使用 `{"private":{"manual_id":"notes-format","name":"摘要格式","text_body":"以條列撰寫摘要。","required_tools":[]}}`。專屬內容跟隨所屬 Agent 或 Group，由 Project 清冊版號固定內容，以 `manual_id` 保存同一資源的識別。

直接呼叫解析 Agent 的掛載。Group 呼叫解析所選 Agent 與該 Group。Agent 掛載的 Harness 優先，未配置時取 Group 的 Harness。既有公司／分配 Harness 和平台治理層沿用現行規則。有同一 Skill 識別時取 Agent 的掛載，平台強制使用的版本優先於 Project 掛載。有效資源清單的 `source` 使用 `project_agent_shared`、`project_group_shared`、`project_agent_private`、`project_group_private` 描述 Workbench 來源。公司、分配與平台資源的來源使用原代號。

掛載缺少必要平台案例的通過證據時，`target_checks` 的受阻項目附 `field` 和 `platform_case`。`/resources/{索引}` 採該目標及 Agent 的生效資源清單順序，由零起算。 [平台案例掛載](rudy-apply-v1.md#平台驗收案例)

目前生效的政策與緊急封鎖在解析時檢查。明確掛載的封鎖引用會限制該路徑，即使其內容因 Agent 優先序而未載入。封鎖回 `409 resource_policy_emergency_disabled`，撤銷固定版回 `409 resource_revoked`。封鎖可透過既有資源政策草稿、第二位具名覆核與發布解除；解除後的新工作恢復。已被圍阻的排隊工作、租約與結果沿用既有防護。移除清冊目標或 Group 成員會阻擋後續嘗試。公司的停止服務、分配解除與 Workspace 停用也會限制後續解析。

同一 Project 內，A2A 與 MCP 的直接呼叫會套用目前清冊中同名直接目標的資源封鎖。執行與結算使用送件時解析的任務快照，冪等重送使用原任務。共用的版本撤銷與緊急政策同時約束實際載入該資源的任務。

## 調度介面

- 探索可用 `Gateway.WorkbenchPublishedCatalog(ctx, WorkbenchConsumerIdentity)`。身分由可信任的呼叫端驗證，依來源 Key、使用者及單一 Project 核對。回傳 `revision`、`direct_agent_ids` 及啟用中 `groups` 的 `strategy`、`agent_ids`。成員可用性於選路時判定。
- 已取得合法消費範圍並持有 Gateway 交易鎖時，以 `op.workbenchPublishedCatalog(scope)` 取清冊，再用 `op.resolveWorkbenchAttempt(scope, target, selectedAgentID, revision, admittedAt)` 解析指定成員。首次接受輸入 `revision=0` 和零值時間。後續嘗試使用任務原來的 `publication_revision` 與接受時間。解析會核對目前清冊仍包含目標及成員、確認 Group 啟用，再以固定版處理內容並重驗政策。停用 Group 的送件與資源解析回 `404 not_found`，同一 Project 的其他目標沿用各自規則。
- 在同一交易保存 `WorkbenchAttemptConfiguration` 的 `publication_revision`、原始 `target` 和 `agent_snapshot`。`agent_snapshot` 包含公司／分配版號、有效 manifest、平台政策快照及 `project_resource_pins`。由 `insertTask` 寫入 `gateway_tasks.agent_snapshot` 時，031 將明確掛載連同有效 manifest 的引用保存到既有任務 pin 表。既有任務的每次嘗試以 `op.pinWorkbenchAttemptResources(taskID, configuration)` 將引用追加至防護集合，並由 PW06 保存獨立的 attempt 快照。租約、工具與結果讀回沿用既有 pin 封鎖檢查。
- Provider／Model 授權、額度、輪流分流與可備援錯誤由調度判定。資源政策封鎖或撤銷須保存實際原因代碼，供監控及前台查閱。 [調度 fixture](fixtures/single-track/dispatch.json)

## 隔離試跑

`P/agents/{agent_id}/evaluation` 提供 `suite`、`quotes`、`runs` 與 `runs/{run_id}`。Agent 是用來比較的實際成員。報價附 `workbench_target:{type,id}`，`baseline`、`candidate` 各用 `{revision}` 或 `{draft_id,draft_version}` 指向 Project 清冊，兩側都須包含該路徑與成員。報價及結果分別記錄基準與候選的 `provider_id`、`model_id`、模型版本與價格版本。案例與報價沿用具名授權、合成或已核准去識別資料、工具替身、費率及成本上限。已封鎖資源會阻擋報價或後續試跑。既有內建試跑支援文字層，套件及需要進階執行環境的政策回傳執行環境不可用的原因。 [Agent 版本試跑](http-v1.md#agent-版本試跑)

`AdminConfig.EvaluationScopes` 使用 `{workspace_id,project_id}`，並各自配置隔離模型帳號。Project 與公司版試跑使用同範圍及 Agent 的案例集，Project 執行紀錄以 `target` 識別，歷史由對應入口讀取。報價綁操作者、版本與執行定義。更新候選草稿須重新報價。試跑記錄 `execution_kind: "evaluation"`，費用寫入隔離試跑紀錄。

在設定專用 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 後，使用 `go test -race -count=1 ./internal/gateway -run 'TestPostgresPublication'` 重跑發布競爭、封鎖解除、跨範圍拒絕與實際隔離試跑。

群組可在 `settings.groups[id].allow_failover` 明確允許改派，預設為 false。發布時固化於版本政策。遠端派送須有未送達或執行前拒絕的證據，重新檢查授權與額度。結果未知時只進行對帳。受管成果預設要求符合 output_schema 的 JSON，文字與檔案須另於 `contract.semantics.artifact_media_types` 指定允許的 MIME 類型。
