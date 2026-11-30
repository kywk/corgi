# 三個產品租戶的 Gateway 整合驗收

Bloodhound、Charlotte 與 LADDI 各自使用一個 Project。重播使用既有 HTTP v1 管理、消費、節點及發布 API，搭配隔離 PostgreSQL、合成宿主、合成 Worker 與合成資料檢索。測試由 runner 內的代理模擬送件回應中斷，由 Worker 模擬節點直連的模型收據。 [HTTP v1 契約](../../contracts/http-v1.md) · [產品租戶規格](../requirements/product-tenants/spec.md)

## 合成配置

| 產品與工作 | Project／Workspace | 公司 Agent | 模型 ID／Project 請求額度 |
| --- | --- | --- | --- |
| Bloodhound · 欄位影響證據解讀 | `pt-bloodhound`／`qa` | `pt-field-impact` | `pt-bloodhound-assistant`／3 |
| Charlotte · 案件假設分析 | `pt-charlotte`／`qa` | `pt-case-hypothesis` | `pt-charlotte-assistant`／5 |
| LADDI · Widget 草稿生成 | `pt-laddi`／`qa` | `pt-widget-draft` | `pt-laddi-assistant`／7 |

三者使用相同的合成使用者 ID 與 Workspace ID，並各自核發限於 `qa` 的消費 Key。每個 Project 另建一個未授權給消費 Key 的 Workspace，以便驗證 Key 的 Workspace 限制。各 Project 的平台上限及政策各允許自己的能力、模型、資源池與 `pt.samples.read`，併行上限、Worker 及資源池容量皆為 1，每次 attempt 預留一次模型請求。Key 與節點憑證由 Gateway 在執行時核發，保存在 runner 記憶體。 [合成配置與樣本](../../integration/testdata/product-tenants.json)

| 合成資料集 | Bloodhound | Charlotte | LADDI |
| --- | --- | --- | --- |
| `shared-evidence` | 讀 `qa` | 讀 `qa` | 讀 `qa` |
| `bloodhound-private` | 讀 `qa` | 拒絕 | 拒絕 |
| `charlotte-private` | 拒絕 | 讀 `qa` | 拒絕 |
| `laddi-private` | 拒絕 | 拒絕 | 讀 `qa` |

合成檢索端先以同一原使用者消費 Gateway 核發的 ToolGrant，再依回傳的 Project／Workspace 與工具核對矩陣。三個 Agent 的目錄版均為 1，初始分配版均為 2，Worker 依派工取得的 `pt-evidence-format.1` 精確解析共用 Skill。Bloodhound 獨立選用已列在目錄的 `pt-evidence-format.2`，經預檢、具名審查及發布升至分配版 3，再以第 2 版復原成第 4 版。驗收會在兩次異動後逐產品核對新任務的快照與 Worker 收到的 Skill。 [發布契約](../../contracts/http-v1.md#配置治理與版本)

## 重播與證據

PM 在具備 Docker Engine 與 Docker Compose 的本機工作站，從儲存庫根目錄執行下列指令。每次使用新的 Compose Project 及 PostgreSQL volume，Gateway 與 runner 透過 Unix socket 連線，測試服務皆無外接網路。第一次建置需要 Go 模組與基礎映像，請先備妥快取或讓建置端取得相依項目。 [整合 runner](../../integration/README.md)

```sh
./integration/run.sh PT
```

| 編號 | 重播斷言 |
| --- | --- |
| PT-1 | 三個產品各探索到自己的 Agent。未授權 Workspace、未分配 Agent、其他 Project 的任務回 `404 not_found`。其他 Project 的節點指定領件回 `204`。模型保留、結算與回收各自入帳，消耗單次租約的模型請求額度後再發一筆回 `409 model_budget_exhausted`。 |
| PT-2 | 各產品可讀共用及自己的私有樣本。另一 Project 消費 grant 回 `404`，未授權的工具操作回 `403`，領域端對其他 Project 的私有樣本退回空內容。Bloodhound 升版與回復期間，Charlotte 和 LADDI 的目錄版、分配版及 Worker Skill 維持原值。 |
| PT-3 | 先將合成操作修訂、原使用者、原送件內容及冪等鍵寫入暫存紀錄。代理收到 Gateway 的 `202` 後中斷回應。模擬重啟從紀錄按原內容重送，只查到一件任務，異內容回 `409 idempotency_conflict`。補件沿用同一任務並取新 attempt，成功結果參照由原使用者讀取，失敗保留 `execution_failed`。 |
| PT-4 | 各產品驗證取消、主動撤銷 Key 及租約回收。晚到完成回 `409 stale_lease`。操作修訂已被取代或原 Key 遭撤銷時，合成宿主拒絕採用結果。撤銷後原 Key 回 `401`。CI 或缺少原使用者時，合成宿主保持 AI 派工關閉。關閉一個產品入口後，其確定性操作可繼續，其他兩產品仍可探索、送件及讀取既有任務。 |

以執行版本、日期、隔離環境、各產品與 PT 編號、HTTP 狀態及錯誤碼、操作修訂和生效版本記錄 PM 結果。需要交叉比對 task、attempt 或冪等鍵時，使用一致的代號，讓站點驗收記錄可對照同一件工作。程式的工作紀錄位於測試暫存目錄，runner 結束會清理測試資料庫。

## 逐產品切換與回復

1. 關閉需要回復的產品 AI 入口。盤點已受理任務，確認待完成任務的領域修訂，對取消任務等待 Worker 確認停止並回收席位。
2. 在該 Project／Workspace 的分配版本清單選好先前的有效版本。呼叫 `POST <分配路徑>/revisions/{revision}/restore`，提供目前生效的 `base_revision` 與回復理由代碼。以具名管理者預檢，依回傳的草稿版本及核准要求完成審查與發布。回復會新增一版，保留來源版以供追溯。
3. 核對目錄、分配、政策與模型版本，確認 Worker 取得預期 Skill。使用該產品的限域 Key 重做探索、送件和結果權限檢查，並抽驗其餘兩個產品。依產品站點簽認重新啟用。 [分配歷史與回復 API](../../contracts/http-v1.md#配置治理與版本)

## 待站點驗收

| 範圍 | 確認窗口與交付 |
| --- | --- |
| PT-A · 正式租戶映射 | 平台、各站點及資料負責人確認 Project／Workspace 隔離層級、管理與資料庫拓撲、正式 ID、資源池、模型綁定、預算門檻、限域憑證及保管人。 |
| PT-B · 共讀與 Skill | DogStack 與資料負責人核准正式資料集、索引、可讀租戶、操作與範圍，領域端實測授權。各 Worker 負責人記下實際可解析的不可變 Skill ID、Agent／分配版本與各自可復原的前版。 |
| PT-C · 各宿主 | 三個宿主交付實作與重啟證據。逐一驗證持久送件、原使用者、操作修訂、冪等鍵、補件／取消／失敗、結果當下的授權及晚到結果的處置。 |
| PT-C／PT-D · Bloodhound CI | Bloodhound 與身分管理者決定是否啟用 CI 派工。若啟用，先核准 CI 憑證驗證、具名原使用者映射與撤銷，再跑正反例。簽認前關閉 CI 自動派工。 |
| PT-D · 站點切換 | PM 跑隔離重播與完整整合。三個站點分別演練撤權、取消、晚到結果、回復及宿主現有確定性流程，填寫去識別化紀錄並簽認後才逐一切換。 |

私有部署清單應逐產品填寫正式 Project／Workspace、Agent 與回復版、Worker 可解析的 Skill、資料集授權矩陣、模型／額度／資源池、憑證保管人與祕密管理系統參照。各站點據此核對生效值並交付驗收紀錄。 [實作追蹤](../tracking/implementation.md#三個產品租戶接入)
