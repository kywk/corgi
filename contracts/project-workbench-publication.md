# Workbench 發布、資源與試跑

PW07 對應 PW-01、PW-04 與 PW-07。Migration 031 以 PW02 確認的 Workspace／Project 對照連接既有公司與分配版本，保存獨立的 Project 發布版本。發布清冊、公司版本與分配版本各有自己的 revision。發布後可用草稿重設基準或回復歷史版。 [HTTP v1 治理](http-v1.md#配置治理與版本) · [OpenAPI](openapi-v1.json) · [PW01 送件 fixture](fixtures/project-workbench/api/dispatch.json)

## Project 發布清冊

以下 `P` 代表 `/v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication`。路徑使用 canonical Workbench ID，Workspace 是 Project 的上層。Gateway 以完整 ID 組合查 PW02 確認的對映，依同一範圍的 grant 驗權。舊版 Project／Workspace ID、名稱及查詢參數都無法替代路徑的範圍。

目前版、歷史清單及單筆發布版開放給該範圍的 `settings.read` 或 `release.publish`。僅具 `settings.read` 時，回傳發布版號與中繼資料、直呼 Agent、Group 成員順序、策略與停用狀態，以及固定的公司／分配版號。資源掛載只回空設定，草稿識別、預檢差異與覆核資料省略。草稿與有效資源解析沿用 `release.publish`；草稿變更、預檢、覆核、發布和回復須具名。既有管理 grant 維持對映後的存取範圍。試跑另驗獨立權限。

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

`ReleaseDraft` 與 `ReleaseRevision` 的 `target` 回傳工作台的 `workspace_id`、`project_id`。`ReleaseReview.scope` 記錄覆核者實際使用的既有 grant 範圍。`target_checks` 逐條列出 `target`、`agent_id`、`reason_code` 及適用的欄位路徑。所有清冊發布都要由提案人和編輯者以外的具名管理者核准。更新草稿或預檢依賴變動時，使用新草稿版本重新取得核准。並行發布、舊版更新及依賴變動回 `409 version_conflict`，保留草稿。欠缺當版預檢或核准、駁回與未解封鎖回 `409 invalid_state`。未認證回 `401`，角色不足及自核回 `403`，未對映或越界查詢回 `404`。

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

`settings` 是清冊完整內容。每筆直接 Agent 與 Group 成員都須有 `agents` 的固定版本，且版本須可由同一 Project 的 PW02 對映和既有分配關聯讀取。Group 成員次序原樣保留。同名 `agent` 和 `group` 依 `target.type` 識別。空清冊使用 `{"direct_agent_ids":[],"groups":{},"agents":{}}` 發布。

`settings.groups[group_id].disabled` 是該 Group 的調用狀態。舊版或省略欄位時視為啟用。停用保留 Group ID、策略、成員與掛載，恢復時設為 `false` 或省略欄位。兩種操作均透過草稿、預檢、雙人覆核與發布才生效，成員和掛載仍依現有預檢規則驗證。歷史發布版與已保存的任務快照可以讀取各自原值。此欄位保存在既有發布 JSON，無資料庫 migration。會讀取該清冊的 Gateway 須升級到支援此欄位的版本後，才能發布含 `disabled: true` 的版本。

## 掛載、優先序與封鎖

`agents[agent_id]` 和 `groups[group_id]` 均接受 `resources.harness` 與 `resources.skills`。每筆掛載使用下列其一。

- 共用資源使用 `{"ref":{"resource_id":"resource-id","revision":2}}`。平台與對映後原 Project 的共用庫沿用原資源 ID、版號、政策、套件附件及租約存取方式。
- 專屬內容使用 `{"private":{"manual_id":"notes-format","name":"摘要格式","text_body":"以條列撰寫摘要。","required_tools":[]}}`。專屬內容跟隨所屬 Agent 或 Group，由 Project 清冊版號固定內容，以 `manual_id` 保存同一資源的識別。

直接呼叫解析 Agent 的掛載。Group 呼叫解析所選 Agent 與該 Group。Agent 掛載的 Harness 優先，未配置時取 Group 的 Harness。既有公司／分配 Harness 和平台治理層沿用現行規則。有同一 Skill 識別時取 Agent 的掛載，平台強制使用的版本優先於 Workbench 掛載。有效資源清單的 `source` 使用 `workbench_agent_shared`、`workbench_group_shared`、`workbench_agent_private`、`workbench_group_private` 描述 Workbench 來源。公司、分配與平台資源的來源使用原代號。

目前生效的政策與緊急封鎖在解析時檢查。明確掛載的封鎖引用會限制該路徑，即使其內容因 Agent 優先序而未載入。封鎖回 `409 resource_policy_emergency_disabled`，撤銷固定版回 `409 resource_revoked`。封鎖可透過既有資源政策草稿、第二位具名覆核與發布解除；解除後的新工作恢復。已被圍阻的排隊工作、租約與結果沿用既有防護。移除清冊目標或 Group 成員會阻擋後續嘗試。公司的停止服務、分配解除與 Workspace 停用也會限制後續解析。

同一對映範圍內，v1 `/v1/tasks` 與 A2A 的直接呼叫會套用目前清冊中同名直接目標的資源封鎖。v1 的執行與結算使用送件時由舊入口解析的任務快照，冪等重送使用原任務。共用的版本撤銷與緊急政策同時約束實際載入該資源的 v1 任務。

## PW06 調度介面

- 探索可用 `Gateway.WorkbenchPublishedCatalog(ctx, WorkbenchConsumerIdentity)`。身分由可信任的呼叫端驗證，比照 PW02 依來源 Key、使用者及單一 Project 的對映核對。回傳 `revision`、`direct_agent_ids` 及啟用中 `groups` 的 `strategy`、`agent_ids`。成員可用性於選路時判定。
- PW06 已取得合法消費範圍並持有 Gateway 交易鎖時，以 `op.workbenchPublishedCatalog(scope)` 取清冊，再用 `op.resolveWorkbenchAttempt(scope, target, selectedAgentID, revision, admittedAt)` 解析指定成員。首次接受輸入 `revision=0` 和零值時間。後續嘗試使用任務原來的 `publication_revision` 與接受時間。解析會核對目前清冊仍包含目標及成員、確認 Group 啟用，再以固定版處理內容並重驗政策。停用 Group 的送件與資源解析回 `404 not_found`，同一 Project 的其他目標沿用各自規則。
- 在同一交易保存 `WorkbenchAttemptConfiguration` 的 `publication_revision`、原始 `target` 和 `agent_snapshot`。`agent_snapshot` 包含公司／分配版號、有效 manifest、平台政策快照及 `workbench_resource_pins`。由 `insertTask` 寫入 `gateway_tasks.agent_snapshot` 時，031 將明確掛載連同有效 manifest 的引用保存到既有任務 pin 表。既有任務的每次嘗試以 `op.pinWorkbenchAttemptResources(taskID, configuration)` 將引用追加至防護集合，並由 PW06 保存獨立的 attempt 快照。租約、工具與結果讀回沿用既有 pin 封鎖檢查。
- Provider／Model 授權、額度、輪流分流與可備援錯誤由 PW06 判定。資源政策封鎖或撤銷須保存實際原因代碼，供監控及前台查閱。 [PW01 調度 fixture](fixtures/project-workbench/api/dispatch.json)

## 隔離試跑

`P/agents/{agent_id}/evaluation` 沿用 `suite`、`quotes`、`runs` 與 `runs/{run_id}`。Agent 是用來比較的實際成員。報價附 `workbench_target:{type,id}`，`baseline`、`candidate` 各用 `{revision}` 或 `{draft_id,draft_version}` 指向 Project 清冊，兩側都須包含該路徑與成員。案例與報價沿用具名授權、合成或已核准去識別資料、工具替身、費率及成本上限。已封鎖資源會阻擋報價或後續試跑。既有內建試跑支援文字層，套件及需要進階執行環境的政策回傳執行環境不可用的原因。 [Agent 版本試跑](http-v1.md#agent-版本試跑)

`AdminConfig.EvaluationScopes` 使用 PW02 對映後的既有 scope，並各自配置隔離模型帳號。Workbench 與公司版試跑使用同範圍及 Agent 的案例集，Workbench 執行紀錄以 `workbench_target` 識別，歷史由對應入口讀取。報價綁操作者、版本與執行定義。更新候選草稿須重新報價。試跑記錄 `execution_kind: "evaluation"`，費用寫入隔離試跑紀錄。

在設定專用 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 後，使用 `go test -race -count=1 ./internal/gateway -run 'TestPostgresPW07'` 重跑 migration、發布競爭、封鎖解除、跨範圍拒絕與實際隔離試跑。
