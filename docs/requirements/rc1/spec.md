# RC1 規格

2026-12-23 定案。[任務表](tasks.md)已完成，Gateway 尚未發布。另見[待環境驗證項目](acceptance.md#尚待環境驗證)與[版本紀錄](../../../CHANGELOG.md)。

## 目標

交付第一個可以凍結的版本。RC1 之後，v1 契約與 Flyway V1 只疊加、不破壞。為此本輪完成三件事：

1. 補完 Skill 與 Harness 的專案層管理，讓 Agent 掛了什麼、實際送出什麼都可以在 Gateway 查到。
2. 讓契約與實作一致，移除不存在的操作、事件與舊名稱。
3. 補上正式環境最低限度的管理者帳號、登入防護與健康檢查，部署相關設定都能以環境變數調整。

決策依據：[ADR-0020](../../adr/0020-resource-mounts-belong-to-agent-version.md)、[ADR-0021](../../adr/0021-freeze-v1-contract-at-rc1.md)。名詞以[詞彙表](../../../GLOSSARY.md)為準。

## 掛載需求

| ID | 規則 | 驗收 |
| --- | --- | --- |
| M01 | 專案管理者可為 Upstream Agent 指定一組有序的掛載，每項為資源 ID 加固定版本。同一資源只能出現一次。 | A01 |
| M02 | 只能掛載同一專案、未封存資源的已發布且未撤銷版本。最多 16 項，文字合計不超過 262,144 位元組。 | A01 |
| M03 | 直連 Agent 的 Card 須宣告 `https://corgi.internal/ext/resource-mount/v1`，否則拒絕掛載並說明原因。 | A02 |
| M04 | 變更掛載產生新的 Agent 版本。已發布的目標繼續使用原版本，直到新版本通過雙人覆核。所屬群組同樣產生候選版本。 | A03 |
| M05 | 覆核者看得到送審版本與目前版本的掛載。 | A03 |
| M06 | 派工時送出已核准版本的全文與 SHA-256，並在建立 Attempt 的同一筆交易寫入該次使用的資源版本。 | A04、A05 |
| M07 | 執行端可回報已載入的版本與摘要。與該次紀錄相符才標記為已確認，不符、重複或逾期的回報不改變紀錄。 | A06 |
| M08 | 沒有回報不影響任務結果。管理台與任務紀錄顯示為未確認。 | A06 |
| M09 | 補件、重派與委派使用各自 Attempt 所屬發布版本的掛載。子專案任務使用發布來源專案的掛載。 | A05 |
| M10 | 可查詢資源的哪個版本被哪些 Agent 的最新版本與線上版本使用。 | A07 |
| M11 | 可撤銷資源版本，不可恢復。掛有該版本的線上目標改為暫停，不再開始新的執行。進行中的執行不中斷。 | A08 |
| M12 | 封存資源後不能發布新版或新增掛載，既有掛載照常使用。 | A08 |
| M13 | 消費端在目錄看到掛載的種類、代稱、名稱與版本，看不到內容。群組顯示成員掛載的聯集。 | A09 |
| M14 | 消費端啟用 `resources/v1` 時，取得該任務最近一次執行的資源版本、摘要與確認狀態。 | A05、A09 |
| M15 | 掛載變更、發布、撤銷都寫入稽核，操作失敗時一併回滾。 | A10 |

### 資料形狀

管理端以整份取代的方式設定，建立時選填，更新時省略代表沿用：

```json
{"resources": [{"resourceId": "res_1", "revision": 3}, {"resourceId": "res_2", "revision": 1}]}
```

送往執行端的 A2A Message 在 `metadata["https://corgi.internal/ext/resource-mount/v1"]` 帶入：

```json
{
  "resources": [{
    "kind": "harness", "resourceId": "res_1", "revision": 3, "slug": "review-rules", "name": "審查規則",
    "sha256": "<全文的 SHA-256>", "contentFormat": "text/plain", "text": "<全文>", "requiredTools": []
  }]
}
```

執行端在 Task、Message 或 Outbound 事件的 `metadata` 以同一個 URI 回報：

```json
{"loaded": [{"resourceId": "res_1", "revision": 3, "sha256": "<自行計算的 SHA-256>"}]}
```

消費端讀到的 `resources/v1`：

```json
{
  "skills": [{"resourceId": "res_2", "slug": "summary", "revision": 1, "sha256": "…", "confirmed": true}],
  "harnesses": [{"resourceId": "res_1", "slug": "review-rules", "revision": 3, "sha256": "…", "confirmed": true}]
}
```

`requiredTools` 只供執行端參考，Gateway 不代為檢查。

### 已確認的意義

已確認代表執行端取得全文、算出的摘要與派工紀錄相同，並聲明用於該次執行。它不代表模型遵守了內容，也沒有離線簽章。

## 契約收斂

| ID | 規則 | 驗收 |
| --- | --- | --- |
| C01 | OpenAPI 的每個操作都有實作，並由測試檢查。 | A11 |
| C02 | 移除平台資源庫與政策（30）、專案資源附件與批次升級（4）、舊角色指派與有效權限（4）、發布治理與收件匣（5）、Key 費用警示（2）、撤權預覽（1），以及無法使用的 OAuth 管理登入。 | A11 |
| C03 | 補上單一專案、單一資源、資源使用情形、資源版本撤銷。 | A07、A08 |
| C04 | 事件目錄只列實際發出的類型：`task.updated`、`publication.changed`。信封欄位改用 camelCase。 | A12 |
| C05 | `receipt/v1` 與 `stop/v1` 的 `nodeId` 改為 `agentId`，三語 SDK 同步。 | A13 |
| C06 | 移除套件型 Skill 與資源草稿審查的殘留欄位。資源發布由單人完成，把關點是掛載它的 Agent 版本。 | A11 |
| C08 | API Key 尾碼為本體的 CRC-32 檢查碼，讓外洩掃描工具可以離線辨識。格式見[金鑰指南](../../guides/consumer-key-governance.md#金鑰格式)。 | A13 |
| C09 | 建立資源的操作回 201。清單一律放在物件的欄位中，之後才能加入分頁。請求不符規格時，400 的 `detail` 指出欄位。 | A11 |
| C07 | 角色固定為 `superadmin`、`workspace admin`、`audit`、`member`（工作區）與 `project admin`（專案），由資料庫限制。 | A14 |

## 營運需求

| ID | 規則 | 驗收 |
| --- | --- | --- |
| O01 | `corgi-gateway create-admin` 建立第一位 `superadmin` 與其工作區。資料庫已有可用的 `superadmin` 時拒絕執行。 | A14 |
| O02 | 管理者可由 API 建立、停用管理者帳號與 LDAP 對應，並管理工作區成員及專案角色。不能移除或停用最後一位 `superadmin`，也不能調整自己的角色。 | A14 |
| O03 | 管理登入依帳號與來源位址限制失敗次數，多實例共用計數，超過回 429 與 `Retry-After`。共用 token 只計來源位址。登入成功、失敗過多與登出寫入稽核。 | A15 |
| O04 | `/healthz` 回報程序存活，`/readyz` 檢查 PostgreSQL 與 Redis。四種模式都提供。 | A16 |

## 環境設定

| ID | 規則 | 驗收 |
| --- | --- | --- |
| E01 | 會因部署環境而不同的設定都可用環境變數指定，不必改程式或重新建置。涵蓋資料庫、Redis、物件儲存、HTTP、管理登入、排程期限、背景工作與日誌。 | A19 |
| E02 | 資料庫可給整條 URL，也可分別指定主機、埠、庫名、帳號、密碼、TLS 與 schema。分開指定的值優先。Flyway 腳本使用同一組名稱。 | A19 |
| E03 | 密碼、金鑰與 token 都可加上 `_FILE` 改由檔案讀取。讀不到檔案時啟動失敗，不退回其他來源。 | A19 |
| E04 | 啟動時一次列出所有不合法的設定，訊息不含設定值。遇到不認得的 `GATEWAY_*` 變數時記錄警告。 | A19 |
| E05 | 多個環境可共用一組 Redis，以 DB 編號或鍵前綴區隔。 | A19 |
| E06 | 管理台的公開網址與登入方式由 Gateway 在執行時提供，同一份映像可用於不同環境。 | A17、A19 |
| E07 | `corgi-bridge` 與 `corgi` 的每個選項都有對應的環境變數，命令列參數優先。部署範本的庫名、帳號、bucket、映像與埠號也都可由變數指定。 | A19 |
| E08 | 變數的說明與預設值只寫在 [gateway.env.example](../../../deploy/gateway.env.example)，由測試檢查與程式一致。 | A19 |

契約上限不開放調整，因為消費端與執行端依賴這些值：請求本文 16 MiB、Outbound 帧 8 MiB、單一成果 32 MiB，以及掛載的數量與大小。

變數名稱屬於 v1 的相容範圍，定版後只新增，不改名。

## 已知限制

工頭可以委派給同專案中尚未送審的工班。這時任務使用工班目前草稿的設定與掛載，沒有經過雙人覆核。已發布過的工班則使用已核准的版本。RC1 保留這個行為，讓工班不必單獨對外發布。需要完整覆核的專案，先核准工班再開放委派。

## 不納入 RC1

以下都可以之後以相容方式新增：平台共用資源庫與強制政策、附件與套件型 Skill、執行時拉取內容、強制確認載入、消費端 OAuth、Prometheus 指標與追蹤匯出、歷史任務清理、跨專案覆核收件匣、Key 費用警示。

RC1 的消費端只支援 Workspace API Key。
