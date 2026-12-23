# RC1 驗收

依[規格](spec.md)的 ID 對應。每項在結案時填入執行方式與結果，沒有執行的項目寫明原因。

| ID | 驗收內容 | 驗證方式 | 結果 |
| --- | --- | --- | --- |
| A01 | 掛載可建立、整份取代、省略時沿用。跨專案、未發布、已撤銷、封存、重複、超過 16 項或 256 KiB 都被拒絕 | Go 測試（PostgreSQL） | 2026-12-23：通過（`TestMountRules`） |
| A02 | Card 未宣告擴充的直連 Agent 不能掛載，回應說明原因 | Go 測試 | 2026-12-23：通過 |
| A03 | 變更掛載後線上版本不變。核准後才切換。群組產生候選版本。覆核清單列出前後掛載 | Go 測試（PostgreSQL） | 2026-12-23：通過（`TestMountsChangeOnlyAfterReview`、`TestReadAnswers`） |
| A04 | Outbound 與 Direct 收到的全文與摘要，等於已核准版本 | Go 測試 | 2026-12-23：通過（`TestOutboundMounts`、`TestDirectMounts`） |
| A05 | 任務資源紀錄與送出內容一致，涵蓋補件、重派、委派與子專案 | Go 測試（PostgreSQL） | 2026-12-23：通過（`TestOutboundMounts`、`TestDelegatedMounts`） |
| A06 | 相符的回報標記為已確認。錯誤摘要、其他 Agent、其他 Attempt 的回報無效。未回報的任務照常完成 | Go 測試 | 2026-12-23：通過 |
| A07 | 使用情形區分最新版本與線上版本 | Go 測試（PostgreSQL） | 2026-12-23：通過 |
| A08 | 撤銷後目標暫停、新任務被拒、排隊任務不派送、群組改由其他成員執行。封存後既有掛載照常使用 | Go 測試（PostgreSQL） | 2026-12-23：通過（`TestRevokedMountStopsNewExecutions`） |
| A09 | 目錄與 `resources/v1` 顯示版本且不含全文，三語 SDK 可讀取 | Go 與 SDK 測試 | 2026-12-23：通過。三語 SDK 另以官方 `a2a-go` v2.9.0 型別確認可並用（Go） |
| A10 | 掛載、撤銷、帳號與角色變更都有稽核，稽核失敗時回滾 | `TestEveryAdminWriteIsAudited` | 2026-12-23：通過 |
| A11 | 契約中的每個操作都有實作與授權規則 | Go 契約測試 | 2026-12-23：通過。整包測試另要求每個操作至少成功回應一次，並逐一比對 OpenAPI（`cmd/corgi-gateway/contract_test.go`） |
| A12 | 訂閱 `task.updated` 與 `publication.changed` 可收到簽章事件，信封為 camelCase | Go 測試 | 2026-12-23：通過 |
| A13 | 三語 SDK 以 `agentId` 驗證回條與停止證據 | SDK 測試 | 2026-12-23：通過：Go（race）、Node.js、Java |
| A14 | 首位管理者命令只能使用一次。帳號、成員與角色操作符合權限，保護最後一位 `superadmin` | Go 測試（PostgreSQL） | 2026-12-23：通過（`TestCreateFirstAdmin`、`TestMemberRules`） |
| A15 | 連續登入失敗回 429，跨實例共用計數，稽核不含密碼 | Go 測試（Redis） | 2026-12-23：通過，含真實 Redis |
| A16 | 相依服務中斷時 `/readyz` 失敗而 `/healthz` 正常 | Go 測試、`integration/gateway-v1.sh` | 2026-12-23：通過 |
| A17 | 管理台完成掛載、送審、核准、撤銷與成員管理 | 瀏覽器操作 | 2026-12-23：通過：Chromium 操作登入、429、掛載排序與改版、送審、另一位管理者核准、撤銷、成員與帳號、390 px 寬度 |
| A18 | 修改 V1 或做出不相容的契約變更時，檢查會失敗 | 契約測試的反例 | 2026-12-23：通過：16 個反例與正例（`TestBreakingChangesAreFound`）、V1 摘要、已發布的變數名稱 |
| A19 | 只改環境變數即可更換庫名、schema、Redis 前綴、埠號與各項期限。錯誤設定一次列出且不含值。範本檔列出程式讀取的每個變數 | Go 測試（PostgreSQL、Redis）、部署腳本檢查 | 2026-12-23：Go 測試通過。更換庫名、schema、Redis DB 與前綴後，四種模式啟停正常。Outbound 測試在 Redis Cluster 通過。HA 範本只檢查變數展開。管理台執行期設定隨 A17 確認 |

## 效能

掛載 16 項、合計 256 KiB 時，比對有無掛載的派工延遲。

2026-12-23 在 Apple M5 Pro（15 核心、24 GB）執行，PostgreSQL 17 與 Redis 7 在本機容器，Gateway 為 `all` 模式。單一消費端依序送件，兩種 Agent 交替，各 140 次，前 10 次不計。

| 量測 | 無掛載 p50／p95 | 16 項 p50／p95 |
| --- | --- | --- |
| 送件到受理 | 18.7／21.5 ms | 22.1／25.1 ms |
| 送件到執行端收到全文 | 18.7／21.5 ms | 23.9／27.2 ms |

每次執行多寫入 16 筆紀錄。這是單機合成負載，不代表正式環境的吞吐量。

## 整合與部署

2026-12-23 在本機執行，全部通過：

- `integration/gateway-v1.sh`：空庫 `migrate`、`validate`，全部 Go 測試開啟競態偵測，四種模式的啟動與關閉。
- `deploy/ha/verify-ha.sh`：兩個 Gateway 輪流回應，停止其中一個後由另一個接手。
- 容器映像：以非 root 使用者啟動，`create-admin`、`/readyz` 與管理台可用。

## 尚待環境驗證

- 既有站台從 RC1 之前的資料庫重建或轉換。
- 以真實模型的 Agent 載入掛載並完成任務。
- LDAP 登入接到實際的公司目錄。
