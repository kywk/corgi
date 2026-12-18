# 資料庫 schema

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，設定見 `flyway.toml`。

```sh
set -eu
: "${FLYWAY_URL:?請注入 JDBC URL}" "${FLYWAY_USER:?請注入資料庫使用者}" "${FLYWAY_PASSWORD:?請注入密碼}"
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- 有本機 `flyway` CLI 就用它，否則 `scripts/flyway.sh` 以固定版本的 `flyway/flyway` 容器映像執行（容器內的 `127.0.0.1`／`localhost` 自動改為 `host.docker.internal`）。
- `V1__baseline.sql` 以 `-- section: <領域>` 分區；每個領域另有 `-- section: <領域>/links`（外鍵、觸發器、檢視，放在所有表之後）。分區主責見[分工任務](../docs/requirements/single-track/delegation.md)。
- Gateway 啟動時比對 `flyway_schema_history` 最新成功版本與 `db/migrations` 最大版本號，不一致拒絕啟動。
- 清空重建只限本地或測試資料庫：`FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`，再 `migrate`。
- Go 測試用 `internal/testdb`：以遷移內容雜湊命名範本資料庫，每個測試複製一份獨立資料庫；`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB`。
- 若使用 Compose，請安排一次性 Flyway 作業並等待 migrate、validate 都成功後才啟動 Gateway。詳見[空庫部署與必要物件檢查](../deploy/README.md)。

## Agent Gateway 的 Flyway 版本

[嵌入清單](embed.go)涵蓋全部遷移。V10 接續 V1～V9，空庫由 Flyway 依序套用。開發期間直接更新 Flyway 初始結構，可修改或整併已合併的版本檔。以空庫執行 `migrate` 和 `validate` 驗證，不保留舊資料或撰寫升級腳本。下表按資料責任列出核對重點，執行時以 SQL 約束為準。

| 版本 | 資料與約束 |
| --- | --- |
| [V10](migrations/V10__agent_gateway.sql) | 消費端、OAuth 綁定、Key 與主體。區分受管與遠端 Agent，記錄遠端版本與核准、授權、業務契約、發布別名與完整成員快照。 |
| [V11](migrations/V11__agent_tasks.sql) | 對話與任務綁定主體，訊息記錄用於送件及續行去重。子案消費端工具呼叫固定於 attempt，同任務的呼叫 ID 唯一。遠端嘗試固定調度快照，與受管 Worker 租約分開。 |
| [V12](migrations/V12__task_events.sql) | 任務事件、訂閱與投遞紀錄。事件只保存識別與狀態等中繼資料，不複製成果本文或網址。 |
| [V13](migrations/V13__task_artifacts.sql) | 成果、分段與物件紀錄。上傳前先登記物件，物件生命週期與任務終態交易分開。 |
| [V14](migrations/V14__push.sql) | 訂閱綁定營運端核准的推播目的地。端點或有效期間變更須另行核准。 |
| [V15](migrations/V15__mcp_tools.sql) | 受管分配與 MCP 工具的核准綁定。工具授權保留呼叫時的核准證據。 |
| [V16](migrations/V16__workflow_identity.sql) | 試點及線性流程以消費端與已解析的主體取代譜系欄位。啟動鍵在 Workspace、Project、消費端與主體內唯一。 |
| [V17](migrations/V17__connector.sql) | Connector 路由固定部署與政策。加密呼叫紀錄供短期交換，已領取的請求不重新排隊。 |
| [V18](migrations/V18__remote_cost.sql) | 子專案、跨區移轉、四層預算與彙總檢視。遠端固定任務費納入預算。每件工作同時最多一筆未釋放費用，續行沿用預留，終態交易成功結算或失敗、取消、拒絕時釋放。 |

消費端授權見[身分契約](../contracts/agent-consumers.md)，任務與成果交付見[A2A 與 MCP](../contracts/a2a.md)，調度與對帳見[費用契約](../contracts/workbench-dispatch-v1.md)。

## PA11 多專案資料契約

直接重建 V1、V10、V11、V14，最高版本仍為 V18。舊庫即使同為 V18 也不能沿用。測試預設以全部遷移的內容雜湊重建範本，指定外部範本時須用同一份 SQL 建立。

- 新增 Project 時省略 `id` 並用 `RETURNING id` 取得 `prj_` 加 UUID。識別不可改，未填的 `slug` 存 NULL。以 Workspace 加 ID 或 Slug 解析後，一律使用正式 ID。封存不可逆。
- `gateway_key_lineages(workspace_id,lineage_id)` 保存名稱、說明、環境、負責人、團隊、流量限制、交接、暫停與整體撤銷。每次核發或輪替在 `gateway_keys` 新增獨立 ID、`token_hash`、`token_mask`、效期。首把的 `supersedes_key_id` 為 NULL，後繼者指向同譜系前一把。單把撤銷及重疊期限留在憑證列，驗證時須同時檢查譜系與憑證。
- `gateway_consumers` 的 ID 獨立產生。先依雜湊解析 Workspace 和譜系，再依專案找該譜系唯一的授權。OAuth 使用 NULL 譜系。首把憑證提交前至少要有一個啟用中專案的有效授權。之後可全數撤權。停權同時設定 `enabled=false, create_subproject=false`，保留 consumer 與任務歸屬。封存只停該專案的授權。
- 正式申請寫入 `gateway_key_requests` 與逐專案的 `gateway_key_request_grants`。核准人須與申請人不同。領取時鎖定已核准的申請，同交易核發並回寫 `status='issued', key_id`。複核依 Workspace 與譜系，成本警示維持各專案、譜系及幣別分開計算。
- 發布別名在專案內唯一。`gateway_target_availability` 依 Workspace、專案、`target_kind`（`agent` 或 `group`）和 `target_id` 儲存開關。未設定視為啟用，仍要檢查發布與授權。Gateway 從當前發布版本取得實體 ID，重新發布不改寫開關。
- 管理交易先以 `SELECT availability_revision FROM gateway_workspaces WHERE id=$1 FOR UPDATE` 鎖定工作區，驗證 revision 後依序鎖專案與目標。異動時由 Gateway 在同交易更新設定、遞增一次修訂並寫入 `gateway_audit`，相同值不增版。新工作的受理交易用 `FOR SHARE` 重驗，跨工作區依 ID 排序。資料庫拒絕修訂倒退。
- 任務分別綁定專案授權、主體與憑證。推播訂閱從任務固定發布與譜系，`push_key_id` 可使用同譜系輪替後的憑證。`gateway_active_push` 重驗目的地、憑證、譜系、授權、read 與目標。OAuth 的 issuer 與主體由傳送端重驗。內部事件沒有發布，不能進入此檢視。

隔離測試庫設好 `GATEWAY_TEST_DATABASE_URL` 後執行 `env -u GOROOT go test -count=1 -v ./internal/testdb ./internal/gateway -run 'TestAgentGatewaySchema|TestAgentTasksSchema|TestAvailabilityTransactions|TestOpenChecksFlywayVersion'`。

## SP11、SP21 子專案資料契約

[V18](migrations/V18__remote_cost.sql) 合併子專案初始結構。由空庫執行本頁的 migrate、validate，使用新範本執行 `env -u GOROOT go test -count=1 -v ./internal/testdb -run '^TestSubprojectAC02$'`。

- 在同一交易鎖定來源 Client 和母案。兩者的 `subproject_policy_revision` 各自從 1 開始。母案 `subproject_limit` 預設 100，與 `gateway_access_client_projects.create_subproject` 共用母案政策版號。Client 的 `subproject_rate_limit` 預設 10。建立權預設關閉，Gateway 另驗母案 discover、身分和 Key。
- 先查 `gateway_subproject_idempotency`，再依母案完整鍵及區分大小寫的外部 ID 查重。用 `gateway_subprojects` 的來源工作區、建立者與成功時間計算最近 60 秒新增數，包含已封存案。數量上限只計同母案未封存列，包含移出者。
- 先寫 suspended 的 Project，再寫關係。觸發器標記投影、建立 epoch 1 和建立者衍生存取。呼叫端同交易寫入冪等摘要與稽核。封存同步寫入投影狀態與關係的 `archived_at`，保留關係與外部 ID。
- `gateway_subprojects` 前兩欄定位目前投影。歷程測試在同一交易切換目前投影、遞增 epoch、關閉前段並以相同時間開新段。移回沿用投影，保留先前歷程。當地專用 Client 禁用 Key 與 OAuth，consumer 和當期映射須同交易建立。歷史映射不可直接作為現權。
- SP21 在 V18 追蹤母案已核准的需求版本，以建立者 Access Client 隔離來源。單案核准建立不可改寫的當地配給版本。子案仍禁止工作流與線性流程。
- 子案任務接受時以當期映射核對來源 Key、lineage、consumer、母案、epoch、授權與配給版本，固定各路由費率。入列時計入待領件的模型請求量，領件後由既有預留計數接手，完成後釋放與結算。驗證入口為 `go test -count=1 -v ./integration -run '^TestSubprojectAC0[678]'`。

## SP3 授權與封存

空庫重建至 V18。V12 提前建立 is_subproject，讓封存前已接受的子案任務仍能完成。V18 固定 grant_id 及來源身分，任務來源約束接受合法衍生或獨立存取，保留明拒、映射與版本檢查。以 [AC10–13](../docs/requirements/subproject/verification.md) 核對逐案交易、歷史結算及重送。

## SP4 跨工作區移轉

- V18 的 `gateway_subproject_transfers` 以來源工作區、申請人與冪等鍵去重。每案最多一筆待決，每個來源 epoch 最多接受一次。申請快照與終態不可改寫。接受交易提交時必須已有目標的下一個歸屬區間。雙方管理權、修訂比對及封存取消由 Gateway 在交易內處理。
- 切換時遞增 revision 和 epoch，`availability_offset` 預設為零且不得為負。來源仍是母案工作區。每次重新建立當地身分映射，配給寫入時核對當期歸屬、來源需求識別碼與版本。撤下舊發布，舊配給改為 retired 並取消預設，同步取消訂閱。舊任務不得重新訂閱。
- `gateway_tasks.source_workspace_id` 由子案關係自動填入，來源 Key、譜系與 consumer 外鍵綁定母案工作區。當地任務保留空的 key_id 與 key_lineage_id。V18 在建立歸屬表後才建立派工檢視。已結束區間的任務按原配給完成，仍檢查工作區、Agent 授權與資源。模型帳本與任務費保留原來源 Key，依接受時的工作區與專案結算。
- 從空庫執行 migrate、validate，再以 `go test -count=1 -v ./internal/testdb -run '^TestSubproject'` 驗證 A1 → B2 → A3 的約束與延後結算。

## SP6 任務成功費預算

V18 包含 gateway_task_budgets 設定表、gateway_task_budget_subjects 歸屬檢視及 gateway_task_fee_exposure 費用檢視。用[唯讀 SQL](../deploy/check-subproject.sql)核對子案資料表與檢視，預期沒有缺項。它不能取代 Flyway validate。若既有庫 V12 或 V18 校驗碼不符，改以本版空庫重新部署。鎖定順序與預留釋放規則見[預算交易](../docs/requirements/subproject/data-model.md#sp61-預算交易)。
