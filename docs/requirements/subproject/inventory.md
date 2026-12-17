# 現況盤點與改動入口

SP1 已由 [HTTP v1](../../../contracts/http-v1.md) 提供建立、查詢及管理政策。SP2 由 Gateway 逐案解析來源與當地映射，僅允許同工作區已核准的 Agent，資料庫驗證任務歸屬與配給版本。SP3 已整合授權、生命週期、批查與批次配置，含三語 SDK、後臺及[實際 Gateway 驗收](../../../integration/README.md)。SP4 已以 V18 的移轉申請、歸屬區間及映射取代早期查詢試驗。歷史投影保留，當期操作使用新映射。控制面見 internal/gateway/sp4_control_store.go，切換見 internal/gateway/subproject_ownership.go，雙實例驗收見 integration/sp4_race_test.go。SP5 由 [三語整合測試](../../../integration/sp5_sdk_test.go)協調[單案範例](../../../examples/subproject/README.md)，獨立驗證原參照與任務歷史。SP5 的 HTTP、SDK 與 schema 沿用 SP4。

SP61 在 V18 加入任務成功費預算與彙總檢視。送件與候補檢查見 [ledger](../../../internal/gateway/task_budget_ledger.go)，管理權限與版本見 [admin](../../../internal/gateway/task_budget_admin.go)。[整合入口](../../../integration/README.md)涵蓋原生與 A2A、跨區競爭、晚結、管理 API 與工作台。以下保留 SP0 盤點基準。

SP02 於 2026-12-16 依 ec6b2d6 重核儲存與授權依賴。[HTTP v1](../../../contracts/http-v1.md) 當時尚未提供建立路由。舊 B5、預留欄位或合成資料不可當放行證據。

| 領域 | 現況 | 改動重點 |
| --- | --- | --- |
| Schema | [V1](../../../db/migrations/V1__baseline.sql) 為 Workspace 複合鍵，[V10](../../../db/migrations/V10__agent_gateway.sql) 有建立權預留 | 核對配給、發布與 V11–V18 歷史依賴，新增關係及版本化歸屬 |
| 控制 | [一般建立](../../../internal/gateway/scopes.go)、[授權](../../../internal/gateway/key_grants.go) 拒絕子案建立權 | 一般建立無法繞過限制，接入 Access Client 管理及子案交易 |
| 身分 | [解析](../../../internal/gateway/consumer_identity.go) 依 Key 所屬 Workspace 找專案 | 先核對來源授權，限定子案映射，保留其他範圍拒絕 |
| 執行 | [握手](../../../internal/gateway/consumer_registration.go) 固定 null／false，[可用性](../../../internal/gateway/consumer_availability.go) 已有摘要 | 同步 [OpenAPI](../../../contracts/openapi-v1.json)、[註冊契約](../../../contracts/openapi-consumer-registration.json)、狀態及所有送件入口 |
| SDK | [Go](../../../sdks/go/registration.go) 限制母案 ID，[Java](../../../sdks/java/src/main/java/com/whippet/corgi/sdk/RegistrationProtocol.java) 與 [Node.js](../../../sdks/node/src/registration.ts) 限制建立權 | 執行端、管理端、型別、錯誤分類、CLI、範例與共用測資同步 |
| 操作 | [授權表](../../../ui/admin/src/keys/grants.tsx) 與 [整合入口](../../../integration/README.md) | 增加工作台、瀏覽器案例、三語同 Key 跨範圍真實派工 |

## SP02／AC01 查詢與拒絕清單

從根目錄執行以下命令。第一項命中 33 個檔案、45 行，含寫入與 SQL 片段。第二項命中 39 處直接 FK，V1、V6、V8、V10 各 31、1、1、6 處。間接依賴另列於下。

```sh
rg -n 'gateway_projects\b' internal/gateway -g '*.go' -g '!*test.go' --stats
rg -ic 'references gateway_projects\b' db/migrations
```

下表檔名相對於 [internal/gateway](../../../internal/gateway)，省略 .go。現有 Workspace 與 Project 複合鍵只能區分兩地，無法區分同地兩次持有。凡需看現況的查詢，須在分頁、計數、授權之前排除非當期投影。

| 入口 | 引用位置 | 應新增的拒絕或隔離驗證 |
| --- | --- | --- |
| 工作區封存、專案欄位、指定 ID、列表、ID 或 Slug、建立、編輯 | scopes 234、246、265、295、323、392、452 | 舊投影不阻擋來源封存、不佔頁、不接受直接 URL 或修改。普通建立拒絕父案及配置欄位 |
| 工作台列舉、具名授權 | workbench_session 37、workbench_authorization 95 | 舊角色與深連結不能看見移出案，移回也不恢復舊角色 |
| Key 清單、速率、直接解析、OAuth、派工 | consumer_availability 31、consumer_identity 98／126／155、workbench_dispatch 59 | 同名 Slug、同名 Client、同譜系文字不能跨域命中。移出案不計入普通清單與速率，OAuth 不沿用母案 Key |
| 全域政策影響、選取、發布清單 | agent_resource_policy_impact 57／89、publication_directory 22、release_inbox 98 | 舊投影不得重複計數或洩漏同名發布 |
| 開關、政策、授權、註冊及心跳 | project_availability、project_status、projects、key_grants、consumer_namespace、consumer_registration、heartbeat_http、heartbeat_remote | 過期 revision、來源 namespace、移轉前快照不得啟用或送件 |
| 配置、發布與評估 | workbench_providers、workbench_publications、release_preflight、evaluation、evaluation_worker | 不重用舊版本、Agent、模型或評估權限 |
| 任務、資源、推播與工作流 | tasks、nodes 352／963／1230、resources、rudy_sandbox_admission 403／471、agent_resource_finish、dispatch_remote_store、enterprise_diagnostics_record、push_delivery、workbench_dispatch_execution、workflow_bindings、workflow_lifecycle | 新件拒絕舊租約及配給，已接任務按原投影完成、釋放與入帳，診斷不跨持有期間 |

## 儲存與歷史讀取

- V1 的 Project 主鍵及 Slug 唯一性都含 Workspace。節點、政策、預算、模型帳本、派工、發布、評估及 Rudy 等直接引用投影，V6 設定與 V8 線性工作流亦然。V10 禁改 Project 鍵及解除封存。移轉保留舊列，以獨立歷程關閉持有區間，移回重用投影並新增 epoch。不得以封存表示移出。另檢查 Slug 衝突、舊授權及冪等鍵重用。gateway.go 的 checkSchemaVersion 只比對 Flyway 版本，目前最高 V18。
- V10 直接引用含目標開關、namespace、consumer、契約、發布、註冊操作。registration_store、consumer_bindings、invocation_target 以 Workspace、Project、Access Client 及需求版本連結候選與配給。繼承限定母案建立者的核准集合，其他身分只能在此集合內逐項授權。不得只靠需求名稱、ID、雜湊或最大版本判斷核准。
- V11 固定任務主體、對話、發布版本、Key、配給與成員。tasks、task_trace、invocation_native 及 V12 的 internal/event/event.go、delivery.go 須以原任務定位，另驗目前讀權及原呼叫主體。V13 的 artifact_delivery、internal/artifact/delivery.go 下載前重驗 owner、task 與物件範圍。拒絕同名主體、已撤權者及移轉後沿用舊下載連結的其他主體。
- V14 的 gateway_active_push、push_config、push_delivery 綁定目的地、任務、發布與憑證。切換時取消舊訂閱，拒絕待投遞事件改送新地址。heartbeat_http 的 ETag 已含 regArgs、Key、操作、目標、實例、Manifest 與快照，須再涵蓋來源授權修訂、母子案、epoch、需求及配給版本。過期條件請求不可沿用 304。
- V15 工具核准、V16 run binding pins 依原配給和主體。V17 Connector 依路由及 generation，無直接 Project FK，禁止舊呼叫改接新路由。V18 remote_costs 與 V1 task_charges 由 task_id 回查，保留終態結算及去重，禁止按目前持有人重新歸帳。

### 原 Key 到目標 consumer 的映射（SP01／SP02 定案，SP11 建立約束）

1. 保留來源 Key、譜系及母案 consumer。依來源 Workspace、Access Client、母案完整鍵與 child_id 驗證關係，重驗操作與目標，單案明拒優先。獨立授權另驗完整路徑。
2. 以來源 Workspace、Access Client、child_id、epoch 明確對應目標 Workspace、Project 及當地專用 Access Client／consumer。當地主體無 Key、無 OAuth 登入，另設用途限制。按此主體建 principal、context 和當地發布配給。禁止同名推導或複製憑證。
3. V11 的 key_backed、Key 及 grant FK 要求同域。目標任務使用當地 consumer，當地 key_id、key_lineage_id 留空。同交易新增不可變來源紀錄，雙端 FK 分別固定來源 Key、譜系、授權與原主體，以及目標任務、母子案、epoch 和配給。歷史讀取由此定位再驗現權。SP11 須防止缺少來源紀錄或誤走 OAuth，並核對 V14 推播、V16 工作流及來源 Key 成本查詢，不能只清空欄位。

## 隔離試驗與證據界線

[測試](../../../integration/subproject_storage_test.go) 使用 internal/testdb.New 複製 Flyway 範本，未設 GATEWAY_TEST_DATABASE_URL 會略過。可從根目錄重跑。

```sh
env -u GOROOT go test -c -o /dev/null ./integration
env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectAC01Storage$'
```

| 子案例 | 實表與模擬範圍 |
| --- | --- |
| CreatorRequirements | 同母案兩服務共用需求 ID 與雜湊，實表核准候選及版本分別只取 writer、reviewer |
| SourceAndEpoch | 實表同名 Client、譜系、兩地同 ID 投影。查詢內模擬來源映射及 A1 → B2 → A3，拒絕同名外域 Key、其他案、撤母授權與舊 epoch |
| TaskAndArtifactFK | 使用 **internal job**，consumer_id、principal、發布及 context 均空，各地用當地 Key。改寫投影或任務歸屬應得 23514，跨域 Key 或附件應得 23503。實表檢查舊件晚完成的結果、事件及物件，任務對 epoch 的關係為查詢內測資 |

三項試驗與既有 TestAgentTasksSchema 結果見[驗證紀錄](verification.md)。後者另證實無當地 Key 的 consumer 任務可綁定當地 principal、context 及發布版本。未實作持久化歷程、橋接交易、正式 consumer 送件或跨域結果授權。上述試驗不涵蓋 HTTP、三語契約、並行切換、推播與實際收據對帳，不能據此放行 SP1。
