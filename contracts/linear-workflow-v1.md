# I5 單線流程 v1（B7b）

## T17 管理端

P = `/v1/admin/workspaces/{workspace_id}/projects/{project_id}`，D = `P/workflow-definitions/{definition_id}`。沿用管理 session、具名人員與 Project 範圍。ID 依 v1 識別碼。無 query，成功均 200 JSON。清冊與試跑限已列入 EvaluationScopes 的專案，未開放時回 404。

| 方法與路徑 | 動作 | body | 回應 |
|---|---|---|---|
| GET P/rehearsals/targets | evaluation.run | 無 | 既有 publication_revision、targets（取 type、id） |
| GET P/workflow-definitions | agent.write | 無 | `{"definitions":[Definition]}` |
| GET D | agent.write | 無 | Definition |
| PUT D | agent.write | [完整可存範例](fixtures/linear-workflow/save.json)，新建 expected_revision=0，更新帶目前 revision | Definition |
| POST D/validate | agent.write | `{"revision":1}` | Check |
| POST D/trial | evaluation.run | 同上 | Definition，含 trial |
| POST D/approve | workflow.approve | 同上 | Definition，須有成功試跑，最後編輯者不得覆核 |
| POST D/publish | release.publish | 同上 | Definition，須已覆核，重驗後凍結 version=revision |
| GET D/versions/{version} | agent.write | 無 | 發布時的 Definition |

Definition 含 workspace_id、project_id、definition_id、revision（從 1 遞增）、graph、updated_by、published_version（未發布為 0）、選填 trial（Check）、approved_by。新草稿清除試跑與核准，保留最近發布版號。相同版本的試跑、覆核與發布成功後重送不重做。Check 如
`{"valid":true,"order":["start","summary","check","draft","end"],"model_requests":2}`。trial 依序隔離模擬派送與覆核，無模型、工具或正式費用。驗證或試跑失敗走 HTTP 錯誤，不寫成功證據。

Graph 格式依範例。nodes 最多 64 個，可選填數字 x、y，順序只看 edges。允許儲存未連線草稿。發布須唯一 start → 至少一個 target → end，中間可穿插 approval。target 可用 agent 或 group，必須在本 Project 當前發布清冊且 publication_revision 一致。start 輸出 json 即宿主 input，第一個 target 接 json，其後接 result_ref（傳入物件含 task_id、result_ref），target 輸出 result_ref，approval 原樣傳遞，end 接 result_ref。target 和 approval 的 timeout_seconds 為 1–86400。model_request_limit 為非負整數，按每步最大模型請求數累加檢查，另受 Project 額度及既有硬成本預算限制。

400 invalid_request（格式、圖、映射），401 未登入，403 權限或政策，404 不存在或不可見，409 version_conflict（版本或前序條件）、model_budget_exhausted、idempotency_conflict、workflow_expired。沿用 Gateway 錯誤封套及資源、費率、限流錯誤。寫入逾時先 GET 查回。

## 宿主

R = `/v1/projects/{project}/linear-runs/{run_id}`，以 Bearer 傳送 Workspace API Key 或 OAuth 存取權杖。Gateway 解析 Workspace、Project、消費端及主體，四者須與啟動時一致。每次操作檢查所有 target 節點的目標 ID，啟動、派工與對帳需 invoke，查詢需 read，取消需 cancel。均回 200 Run。宿主輪詢 GET R，依 status 推進，禁止盲目重建。

| 路徑 | POST body |
|---|---|
| /v1/projects/{project}/linear-runs | `{"definition_id":"handoff","version":1,"input":{"doc":"demo"},"idempotency_key":"start-1"}` |
| R/dispatch | `{"node_id":"summary"}`，run_id + node_id 唯一，只派當前 target |
| R/cancel | `{}`，停止後續派工 |
| R/reports | `{"task_id":"task-1","attempt_id":"attempt-1","outcome":"unknown"}`，可再以 applied 或 not_applied 結案 |
| P/linear-runs/{run_id}/approval | 管理 session，workflow.approve，指定且非原使用者，`{"node_id":"check","task_id":"task-1","approval_version":1}` |

Run 含 run_id、definition_id、version、status、node_id、steps 陣列。各派工紀錄含 node_id、task_id、status、reserved_requests，選填 attempt_id、result_ref、outcome。只有宿主 GET 會傳回通過存取檢查的成功結果參照。ready 可派，running 等待工作，waiting_approval 附 approval_version（前一工作 lease_version）、task_id，兩種等待均附 deadline（UTC）。結果不明 reconciliation_required 先對帳，禁止重派，結案後停止。終態 succeeded、failed、cancelled、expired。工作詳情與收據沿用 task_id，稽核 request_id 為 run_id。版本及執行證據隨專案保留，無單筆清除端點，本機測試以整庫重建清除。

## 交易、證據與驗收

- V8 的 gateway_linear_definitions 以 Workspace、Project、定義與版本為主鍵，0 為草稿。只新增正版本快照。gateway_linear_runs 以 run_id 為主鍵，V16 以範圍、consumer_id、user_id（解析後的 principal ID）和啟動鍵合併唯一，另索引到期時間。gateway_linear_steps 以 run_id、node_id 為主鍵，task_id 唯一。
- 派工在同一交易內核對當前清冊版本、模型與額度，記錄步驟上界並排入工作。清冊版號漂移時停止新派工，既有工作依受理快照處理。領件交易先預留專案額度才交付，模型呼叫沿用成本帳本。Group 取成員最大值，只在確認未送達時允許既有調度切換。硬預算依幣別檢查模型費用上界，任務成功費另計。
- 輸入在首次派工或取消後從 run 清除。進行中與待對帳的工作保留內容，終態依既有清理窗口處理。以 GET R 的 steps 回查工作，以 task_id、attempt_id 串接管理診斷、model_receipts 與 costs。對帳不改寫原收據。
- [宿主範例與局部驗收](../examples/linear-workflow/README.md)
