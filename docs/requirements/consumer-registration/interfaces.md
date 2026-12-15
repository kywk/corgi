# HTTP 與握手介面草案

本頁為 CR0 凍結依據，尚未上線。現行入口見 [HTTP v1](../../../contracts/http-v1.md)。欄位、錯誤碼及管理路徑為建議實作值，CR0 以 OpenAPI、正反例及三語測試對齊。範例中的短 ID 代表不透明識別碼，實際 Project ID 沿用正式格式。

## 消費端

以 Bearer API Key 驗證，回應禁止共用快取。沿用最外層 projects 陣列，項目直接改為物件，不接受舊字串格式。SDK 每次只送一個 Project。以 index 對應輸入，正式 ID 綁定後禁止跨專案重解。以下為已配置的最小交換。

```json
{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"ref":"accounting","manifestVersion":"1.0","source":"manifest","accessClient":"ac_erp","agents":[{"name":"invoice-reviewer","bindingId":"bind_review","bindingRevision":7}]}]}
```

```json
{"protocolVersion":"1.0","supported":["agent_bindings","incremental_sync"],"negotiated":["agent_bindings","incremental_sync"],"projects":[{"index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789abc","accessClient":"ac_erp","available":true,"missing":[],"agents":[{"name":"invoice-reviewer","bindingId":"bind_review","bindingRevision":7,"enabled":true,"online":"online","available":true,"ready":true}]}],"errors":[]}
```

首輪帶自訂內容者另送 manifestHash、資源索引（kind、完整名稱、contentHash）與 Agent 需求及其摘要。回應 missing 只列可提交的項目。權限不足只給可見錯誤，不洩漏資源是否存在。首次狀態須附[有效期限](heartbeat.md)，上例省略時間及診斷欄位。

下表 P 代表 `/v1/projects/{projectId}`。

| 入口 | 輸入與效果 |
| --- | --- |
| POST /v1/handshake | 比對與協商，不建申請。plan 只讀取差異。必要能力不支援回 unsupported_capability |
| POST P/registrations | 帶 manifestHash、完整索引、需求關係與缺漏正文。逐項驗權、重算、查核已知參照後組成申請。首次 201，重送 200。回 registrationId、items、狀態與原因 |
| GET P/registrations/{id} | 只回本 Client 可見的項目、相依、修改建議與核准狀態，不洩漏審核者私人資訊 |
| GET P/bindings | 依 discover 與目標限制分頁，cursor 綁定範圍。無探索權可透過握手精查已知且有權呼叫的需求 |
| GET P/availability | 依本次需求摘要查詢或查已授權探索清單。回傳 Project 與各 Agent 快照。無探索權、未知摘要時回到逐項握手，不擴大結果 |
| 原生業務請求 | 原訊息附 bindingId、bindingRevision。驗證與目標、需求及主體的關聯。同一 messageId 重送需相同輸入與配給版本 |

無 Session。尚未註冊的未知需求由 SDK 依握手結果保留，不能因完整清單缺少項目就消失。大型或未儲存索引以單次 POST P/availability/query 傳入已知需求參照，與 GET 共用驗證及快照語意，每週期擇一。此備案在 CR0 以最大清單測試決定。

### 補送範例

已獲授權的 Namespace 為 erp，只有 check 缺少正文時，SDK 依下列結構補送。此例只註冊一項資源，摘要欄位用佔位值表示；實際計算見 [Manifest](manifest.md)。

```json
{"manifestHash":"<manifest-digest>","resources":[{"kind":"skill","name":"erp.check","contentHash":"<resource-digest>","content":"檢查必填欄位。"}],"agents":[]}
```

```json
{"registrationId":"reg_demo","items":[{"kind":"skill","name":"erp.check","revision":1,"status":"pending_review","actionRequired":"admin"}]}
```

若補送前參照被撤銷，重新比對後只阻擋相依項目。對缺漏資料、同名衝突與權限不足的項目回傳可見原因。申請單 ID 不提供其他 Client 的讀取權。

## 錯誤及重送

| 結果 | 判定與處理 |
| --- | --- |
| 400、413 | 格式、重複欄位、非法名稱、摘要不符或超限，整份無效請求不落庫 |
| 401 | 無效 Key，該憑證的專案全數失效 |
| 403、404 | 已知動作未授權或身分不符。不可見的 Project、任務、資源與不存在者同形 |
| 200 逐項結果 | 有效握手中的個別拒絕、未配給、待審或已撤銷。保留其他成功項目 |
| 409 | 過期草稿、重送鍵內容衝突、版本失效或配給不唯一。重新比對，不改版本重送業務 |
| 429、502–504、暫時網路錯誤 | 遵循 Retry-After。只自動重送可安全重試或有相同冪等識別的操作 |

每個錯誤包含 code、message、retryable、actionRequired、traceId 及適用的 retryAfter（秒）、index、reasons。主因優先順序為身分與範圍、撤銷、審核與版本、相依與政策、執行環境。權限不足先裁切資訊。未辨識的必要安全欄位一律阻擋。

## 管理入口

建議沿用具名管理會話，在既有 Workspace／Project 管理路由下提供下列相對操作。管理端讀寫均重新檢查指派及動作。

| 操作 | 必要資料與輸出 |
| --- | --- |
| GET registrations、registrations/{id} | 狀態、Client、類型、游標、版本差異、相依及待處理人員 |
| POST registrations/{id}/preview | 回傳候選、缺少條件、權限差異與受影響配給 |
| POST registrations/{id}/test | 固定候選版本與政策，回試跑 ID，沿用既有隔離試跑 |
| POST registrations/{id}/decisions | 每項帶 itemId、expectedRevision、動作、理由、適用的 evidenceId；回逐項結果 |
| POST bindings/{id}/actions | 版本、啟用／停用／退役／撤銷、理由，回新狀態與影響 |
| POST access-clients/{id}/export | 指定 Project、配給版本與匯出模式，重驗正文權限、記錄稽核 |
| GET access-clients/{id}/instances | 有效執行個體及版本彙總，依可見 Project 裁切 |

所有寫入以操作識別去重。決策成功與稽核同交易。過期證據回 409 並要求重新檢視差異。
