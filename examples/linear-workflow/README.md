# 單線宿主（Python 3.9 以上）

1. 在已設定 EvaluationScopes 的測試 Project 準備發布目標與可領件節點。依 [I5 契約](../../contracts/linear-workflow-v1.md) 從 rehearsal 清冊取得實際目標及 publication_revision，替換 [草稿](../../contracts/fixtures/linear-workflow/save.json) 中兩個目標、指定覆核者與模型額度。以 handoff 為 definition_id，PUT 草稿後依序 validate、trial、另一人 approve、publish。GET versions/1 核對快照。
2. 請管理者為同一 Access Client 與 Project 的每個目標[指定唯一有效預設配給](../consumer-registration/README.md#標準協定與-worker)，發布版須符合流程快照。啟動時 Gateway 固定各節點的配給版本，派工時重驗。遇到 409 先查原流程與版本，勿以新鍵重建。宿主從機密管理注入 `GATEWAY_TOKEN`（Workspace API Key 或 OAuth 存取權杖），設定 `GATEWAY_URL` 為 Gateway 基底（不含 /v1），設定 `GATEWAY_PROJECT` 為 Project ID 或 Slug。啟動、派工、查詢、取消、對帳皆使用 `/v1/projects/{project}/linear-runs`，後續操作固定使用同一個 Project ID。同一流程需維持相同消費端與主體，並對每個目標具備 invoke、read 及取消時所需的 cancel 權限。在本目錄執行，輸出含結果參照，請限制存取。

   ```sh
   echo '{"definition_id":"handoff","version":1,"input":{"doc":"demo"},"idempotency_key":"start-1"}' | python3 host.py start
   ```

3. 遇到 waiting_approval 時，指定人員以管理 session 向 /v1/admin/workspaces/{workspace}/projects/{project_id}/linear-runs/{run_id}/approval 送出回應內的 node_id、task_id、approval_version。宿主執行 `python3 host.py resume "$RUN_ID"`。如失去啟動回應，使用相同請求及原鍵重送。已知 run_id 時一律 resume 查回。
4. 停止用 `python3 host.py cancel "$RUN_ID"`。若需對帳，先依 task_id、attempt_id 核對宿主實際寫入紀錄，以 `python3 host.py report "$RUN_ID"` 從 stdin 讀取契約中的對帳 JSON。證據不足用 unknown，確認已寫入用 applied，確認未寫入且已阻止後續寫入才用 not_applied。對帳不會重新派工或替代模型帳本結算。

在本目錄執行 `python3 -B -m unittest -v test_host` 驗證路徑與拒絕無效專案。離線驗證可從儲存庫根目錄執行 `python3 -B integration/linear_workflow_host.py`。具 Flyway 測試環境時再執行 `go test ./internal/gateway -run '^TestPostgresLinearWorkflow$' -count=1`。
