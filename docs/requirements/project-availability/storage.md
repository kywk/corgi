# PA01 · AT-01 儲存與管理清冊附表

[實作清冊](inventory.md) · [交易規則](data-model.md) · [管理權限](admin.md) · [驗收結果](verification.md#逐項證據)

## Flyway 與身分

| 範圍 | 現行資料與程式 | 應驗證的條件 |
| --- | --- | --- |
| PA11 | [V1](../../../db/migrations/V1__baseline.sql) 保存 Workspace、Project、Key 譜系、憑證與申請授權。[V10](../../../db/migrations/V10__agent_gateway.sql) 保存專案 consumer、發布與目標開關 | 正式 ID 由資料庫產生。Slug 在 Workspace 內唯一，發布別名在 Project 內唯一。時間與狀態限制同時檢查譜系及憑證。 |
| PA11、PA22 | [V11](../../../db/migrations/V11__agent_tasks.sql) 固定任務歸屬。[V14](../../../db/migrations/V14__push.sql) 在投遞前重驗 | 輪替不改變原任務歸屬。撤權後禁止投遞。同一把 Key 在另一專案也不能讀取原任務。 |
| PA12、PA21 | [身分](../../../internal/gateway/consumer_identity.go)與[握手](../../../internal/gateway/consumer_availability.go) | 憑證雜湊定位 Workspace 與譜系，專案決定 consumer。無效憑證回 401。不可見專案直接查詢回 404，握手則逐項拒絕。 |

依[資料庫說明](../../../db/README.md)以空庫執行 Flyway migrate、validate。測試庫由相同遷移建立的範本複製。版本號相同不代表可以沿用不同內容的舊庫。

## 管理寫入

- [Key 管理](../../../internal/gateway/key_management.go)依 Workspace 及譜系處理，修改 grants 時以整份清單替換。核發與交接依[治理管理路由](../../../contracts/http-v1.md#消費端治理管理路由)分開操作。僅具唯讀權限的清單不得使用真實 Key 或譜系識別。
- [專案及目標開關](../../../internal/gateway/project_availability.go)與[專案生命週期](../../../internal/gateway/project_status.go)分開處理。工作區修訂衝突回 409，封存不可逆。跨專案授權不得因單一專案封存而一併撤銷。
- [發布](../../../internal/gateway/publication_store.go)以專案限定別名。目標開關依實體種類與 ID 保存。管理寫入與新工作受理的鎖定順序見[資料契約](../../../db/README.md#pa11-多專案資料契約)。

## 範例與整合交接

[呼叫端清冊](clients.md)列出三語回歸及實測。成本警示仍以專案、譜系和幣別區分，見[成本範例](../../../examples/consumer-costs/README.md)。
