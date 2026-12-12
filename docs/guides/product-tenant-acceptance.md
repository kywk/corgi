# 三個產品租戶的 Gateway 整合驗收

Bloodhound、Charlotte 與 LADDI 各自使用獨立的 Workspace 與 Project。以下是[產品租戶](../requirements/product-tenants/spec.md)的站點驗收設計，使用合成資料。外部宿主、資料集授權與產品情境須由各站點另驗。

## 準備

| 產品 | 合成情境 | 專屬資料 |
| --- | --- | --- |
| Bloodhound | 欄位影響證據解讀 | `bloodhound-private` |
| Charlotte | 案件假設分析 | `charlotte-private` |
| LADDI | Widget 草稿生成 | `laddi-private` |

1. 先設定具 CREATEDB 的隔離 `GATEWAY_TEST_DATABASE_URL` 與 Flyway，從根目錄執行 `./integration/run.sh workbench`。此案例只驗[共用發布與範圍隔離](../../integration/README.md)。
2. 對每個站點依[上游指南](agent-publication.md)授權、分配與發布。記下別名、契約版本、公司與分配版號、模型、預算、資源池及固定 Skill。各自核發[消費端憑證](consumer-integration.md)，工具授權與節點憑證分開。
3. 設定合成檢索服務，驗證工具授權後按 Workspace、Project 與領域權限限制資料。各產品僅可讀 `shared-evidence` 與自己的專屬資料。

## 站點驗收與證據

| 編號 | 預期結果 |
| --- | --- |
| PT-1 | 各產品只探索到獲准別名。交換憑證後無法讀取另一產品的任務。核對模型預留、結算、額度耗盡與租約回收。 |
| PT-2 | 跨 Project 消費工具授權遭拒。逐站確認共用與私有資料權限。只更換 Bloodhound 的固定 Skill 並重新發布，核對另外兩站的快照不變。 |
| PT-3 | 宿主保存登入者、操作修訂、發布別名與訊息。模擬 A2A 送件回應遺失，重啟後同一 `messageId` 與原內容取得同一任務，改內容遭拒。支援補件時沿用任務和對話 ID，另給新訊息 ID。完成後驗證 Artifact。 |
| PT-4 | 驗證取消、撤權及租約回收。拒絕晚到或已被取代的結果。無法確認登入者時關閉自動派工。停用一站時，其餘兩站仍可送件。 |

以去識別化代號記錄版本、產品、操作、訊息、任務、實際成員、費用、狀態與拒絕結果。實際站點設定及驗測紀錄僅放私人環境入口。

## 逐產品切換與回復

1. 關閉需要回復的產品 AI 入口。盤點已受理任務，確認待完成任務的領域修訂，對取消任務等待 Worker 確認停止並回收席位。
2. 在該 Workspace 所屬 Project 的發布版本清單選好先前的有效版本。呼叫 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/revisions/{revision}/restore`，提供目前生效的 `base_revision` 與回復理由代碼。以具名管理者預檢，依回傳的草稿版本完成雙人覆核與發布。回復會新增一版，保留來源版以供追溯。
3. 核對目錄、分配、政策與模型版本，確認 Worker 取得預期 Skill。使用該產品的限域 Key 重做探索、送件和結果權限檢查，並抽驗其餘兩個產品。依產品站點簽認重新啟用。 [發布歷史與回復 API](../../contracts/project-workbench-publication.md)

## 待站點驗收

| 範圍 | 確認窗口與交付 |
| --- | --- |
| PT-A · 正式租戶映射 | 平台、各站點及資料負責人確認 Project／Workspace 隔離層級、管理與資料庫拓撲、正式 ID、資源池、模型綁定、預算門檻、限域憑證及保管人。 |
| PT-B · 共讀與 Skill | DogStack 與資料負責人核准正式資料集、索引、可讀租戶、操作與範圍，領域端實測授權。各 Worker 負責人記下實際可解析的不可變 Skill ID、Agent／分配版本與各自可復原的前版。 |
| PT-C · 各宿主 | 三個宿主交付實作與重啟證據。逐一驗證持久送件、原使用者、操作修訂、訊息 ID、補件／取消／失敗、結果當下的授權及晚到結果的處置。 |
| PT-C／PT-D · Bloodhound CI | Bloodhound 與身分管理者決定是否啟用 CI 派工。若啟用，先核准 CI 憑證驗證、具名原使用者映射與撤銷，再跑正反例。簽認前關閉 CI 自動派工。 |
| PT-D · 站點切換 | PM 跑共用整合與站點案例。三個站點分別演練撤權、取消、晚到結果、回復及宿主現有確定性流程，填寫去識別化紀錄並簽認後才逐一切換。 |

私有部署清單應逐產品填寫正式 Project／Workspace、Agent 與回復版、Worker 可解析的 Skill、資料集授權矩陣、模型／額度／資源池、憑證保管人與祕密管理系統參照。各站點據此核對生效值並交付驗收紀錄。 [實作追蹤](../tracking/implementation.md#三個產品租戶接入)
