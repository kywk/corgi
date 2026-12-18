# SP8 介面與資料責任

[規格](spec.md) · [HTTP v1](../../../../contracts/http-v1.md) · [子案串接](../../../guides/subproject-consumer.md) · [執行錯誤](../sp7-consumer-impact.md)

## 四組配給的配置目標

| 來源 | 註冊及執行 | 必要資源 | 驗證 |
| --- | --- | --- | --- |
| CP × DeepSeek、CP × Muse | 一般專案，Java SDK 使用 cp-assistant | cowyao 下 cp-navigation、cp-data-query、cp-answer-contract 及 Answer v2 | 兩次獨立輪次，逐次核對串流、內容、完成與讀回 |
| 惠比特 × DeepSeek、惠比特 × Muse | 母案申請 workspace-setup、qa-author 及 whippet 下八份技能，Go SDK 於子案呼叫 | 管理端固定版本套件、當地單一 Agent 配給與兩角色業務輸入輸出 | 兩角色皆取得可用配給，兩個系列各完成至少一筆真實業務任務 |

四組是驗收組合，無須並存四個預設目標。先確認各 Manager 能向兩個授權範圍供應模型，按需為不同契約分設 Agent、Worker 或宿主設定。不得以共用驗測問答程式冒充客服或撰稿。Skill 名稱、版本及摘要以實際鎖定的 Manifest 和套件核對。

## 操作與授權

| 主體 | 操作 | 驗收要點 |
| --- | --- | --- |
| 管理會話 | 資源授權、發布、試跑、覆核、配給、啟停、稽核 | 後臺實際修改、重載、讀回並比對 API。以唯讀會話驗拒寫 |
| 一般專案或母案註冊身分 | 依需求給 requestAgent、registerSkill、namespace 與相依資源 | 申請後逐項查審核，母案與子案不可交換註冊入口 |
| CP 執行身分 | discover、invoke、read、cancel 及指定目標 | 不授 createSubproject，不送 consumerTools |
| 惠比特執行身分 | 母案明授 createSubproject，對應範圍有 discover、invoke、read、cancel；有合法補件才授 resume | 子案握手只 discover。建立權不隱含啟用、管理、租約、核銷或註冊權 |

### CP

瀏覽器用客服 API 的 GET /catalog、POST /messages、GET /turns/{turn_id}。後端把 turnId、contextId、taskId 與 traceId 關聯，透過 Java SDK 連線、訂閱及 streamMessage，按需 getTask、cancelTask。核對 Gateway 公開 HTTPS 基底、部署前綴及獨立 Artifact 儲存，實測 getTask 與 cancelTask 路由可達。一般專案依握手正式 ID、原 Key、受理時的需求名稱和任務 ID 查回及取消。查詢使用 GET，取消使用同一路徑加 `:cancel` 的 POST，詳見[原生任務契約](../../../../contracts/http-v1.md)。使用 `metadata_only` 時，首次交付即驗證並保存下游成果，重連後核對原任務與狀態。保留串流分段與取消，宿主期限小於後端期限，後端期限小於前端期限。連續送件需區分席位不足、同一輪重送與不同輪次。input_required 依客服現有失敗流程處理，不將工具參數回傳給瀏覽器。

### 惠比特

1. 以管理來源註冊母案。工作區未設預設且未選用時零子案。首次指派或套用預設 Corgi 時，以工作區為單位持久化來源、母案、建立鍵、內容及外部識別碼 `whippet-<workspaceID>`。兩角色共用建立意圖。重啟後回收過期工作租約，禁止並行建立不同意圖。
2. Go SDK 對應 `POST /v1/projects/{parent}/subprojects`。201 新建，原鍵原文重試 200。回應不明先以同一母案及 externalProjectId 精確查回，驗一致才綁定。404、衝突或不可見先核對授權及既有意圖，429 延後對帳。不可換鍵另建。
3. 保存正式子案 ID，對照惠比特 `GET /api/workspaces/{id}/corgi-link` 與 Corgi 清單。必要時由 `POST /api/workspaces/{id}/corgi-link/reconcile` 觸發對帳。查詢需 UseTests，對帳需 ManageSettings 並提供 requestId，另驗一般使用者不能強制對帳。解除角色後保留映射。停用、封存、來源變更或撤權時禁止自動改指。
4. 以子案握手及 availability 判讀每個需求。使用已核准需求名送件。保存 runID、原身分參照、子案 ID、需求名、messageId、taskId 及必要的 contextId。不得存明文 Key。重啟依原身分讀取，使用 SDK GetTask、CancelTask。取消須呼叫 `POST …/tasks/{taskId}:cancel`，裸 POST 拒絕。
5. 原生 queued、working、cancelling 持續觀察，input_required、auth_required 等待合法處理，completed 才採用通過業務驗證的輸出。failed、canceled、rejected 均停止。取消與完成競爭時保留伺服器終態，不因晚到結果再次執行。現權不足 403、錯案錯人 404、換配給或移轉 409 各保留原因與 traceId，詳見[錯誤矩陣](../sp7-consumer-impact.md)。

## 版本與資料最小化

每次發布建立一份私人清單，列四個來源版本、SDK 來源 SHA 和封裝摘要、Gateway／前端／Server／Worker 映像或執行檔摘要、套件摘要、資料庫識別與 Flyway 結果。執行證據只保留必要的關聯 ID、時間、狀態與摘要，移除 Authorization、Cookie、個資、原始提示及回應。APM 或管理後臺的模型設定只代表預期路由，須以實際 attempt 及節點執行紀錄驗證。
