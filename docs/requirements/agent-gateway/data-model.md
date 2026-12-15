# Agent Gateway 資料模型與交易設計

[Flyway 遷移](../../../db/migrations/)是實體結構依據。下文省略 `gateway_` 前綴，交易與保存要求依[規格](spec.md)驗收。獨立與內嵌宿主共用資料存取。SDK 型別留在協議層。

| 版本 | 實體變更 |
| --- | --- |
| V1 | 工作區、專案與 Slug、Key 譜系、憑證版本及逐專案申請授權，見 [Flyway 資料契約](../../../db/README.md#pa11-多專案資料契約) |
| V10 | consumers、oauth_clients、principals、遠端發現及核准、契約與發布版本 |
| V11～13 | contexts、messages、remote_attempts、任務轉移約束、事件觸發器、訂閱投遞、成果與物件 |
| V14～16 | push_destinations、mcp_tools、工作流身分 |
| V17～18 | connector_routes、connector_calls、remote_costs。每個任務至多一筆未釋放的固定費用，待確認用量另由 remote_attempts 追蹤。 |

## B1　身分、登錄庫與發布

`S` 代表有序欄位組 `(workspace_id, project_id)`，以複合外鍵指向 `projects(workspace_id, id)`。以下含 S 的關聯，其父表須有對應複合主鍵或唯一約束，子表連同 S 一起參照。公司目錄可跨 Workspace 共用，使用權逐層縮小。

| 關聯 | 鍵與約束 | 用途 |
| --- | --- | --- |
| consumers | 全域主鍵 id，唯一 (S, id)，S 必填且不可改綁 | 每個消費端身分只屬一個 Project。跨專案另行登錄獨立身分。 |
| oauth_clients、key_lineages、keys | OAuth 用 issuer、client_id 識別已登錄的 consumer。Key 的 token_hash 唯一，憑證以 (workspace_id, lineage_id) 連到譜系 | 依譜系及指定專案取得獨立 consumer。輪替保留譜系，每次重驗憑證、譜系、授權與目標。 |
| principals | 唯一 (S, consumer_id, kind, issuer, subject)，唯一 (S, consumer_id, id) | 區分服務本身與委派使用者。服務使用固定的非空識別組合，委派採已驗證的發行者與使用者主體。避免 NULL 破壞唯一性，不儲存存取權杖。 |
| company_agents、remote_agents、remote_revisions | 共用公司 Agent ID，遠端設定一對一，版本鍵 (agent_id, revision) | 公司目錄以 kind 區分受管與遠端。遠端版本保存 Card 來源、核准後的端點、協議能力、摘要與審核紀錄。認證僅存秘密參照，健康觀測、最近發現版與核准版分離。 |
| agent_grants、project_agents | 授權鍵 (workspace_id, agent_id)，分配鍵 (S, agent_id) 同時參照授權及 Project | 拆開受管專用的 Provider、模型與執行環境約束，保留受管路徑的完整檢查。遠端不必建立模型。 |
| contracts、contract_versions | (S, contract_id, version) 唯一，已發布版本不可變 | 保存輸入與輸出結構、語意、能力、副作用、冪等、逾時及保存承諾。引用公司層能力時仍核對 Project 授權。 |
| publications、publication_revisions | 發布鍵 (S, id)，正規化 alias 在 (workspace_id, project_id) 內唯一，版本鍵 (S, publication_id, revision) | 別名與執行者分離。版本參照同範圍契約及單一 Agent 或 Group，兩者互斥。停用保留別名，防止舊網址指向其他對象。 |
| publication_members | (S, publication_id, revision, agent_id) 唯一，參照發布版本與 project_agents | 從審核通過的發布快照固定候選名單、策略順序與各成員設定版本。遠端成員固定核准版。 |

沿用 release_drafts、release_reviews 與 release_revisions 的審核流程。以同一交易鎖定 Project 發布版本、核對預期版本、授權及全部候選的業務契約，寫入不可變版本、成員與稽核，再切換目前版本指標。直接發布也只允許一位有效成員。新增 (S, 啟用狀態, alias) 目錄索引與 (agent_id, S, publication_id) 反查索引。上游同步僅產生待審差異，已確認不相容時阻擋執行與交付。

## B2　任務、執行與交付

### 歸屬與去重

- contexts 以 (S, consumer_id, principal_id, context_id) 唯一識別，參照 principals。tasks 保留全域 id，消費端任務以完整歸屬鍵參照 context，另參照同 S 的發布版本與政策快照。內部演練、工作流程父子關聯與管理查詢保留各自來源和授權，無須偽造消費端發布。管理與消費端查詢分開。
- messages 的送件唯一鍵為 (S, consumer_id, principal_id, publication_id, message_id)。保存請求摘要、task_id 及訊息順序，摘要涵蓋動作、指定的對話與任務、內容及附件摘要，排除傳輸重試資訊。以唯一鍵序列化並行重送，同摘要回原任務，不同摘要拒絕。目標改版不改變重送鍵。每次回覆仍驗權。保留去重資料期間不需保留原文。
- 內部任務去重與消費端 messages 主鍵分開。消費端清單索引採 (S, consumer_id, principal_id, updated_at DESC, id DESC)，對話查詢在排序欄前加 a2a_context_id。保留管理端範圍索引。Key 歸因可空，OAuth 不製造虛擬 Key，連帶核對 attempts、task_charges、model_ledger、稽核及工作流程的歸因欄位。

### 狀態與一致性

1. **受理**。交易內確認目前身分、發布、政策與預算，取得去重鍵，建立或驗證對話，寫入任務、訊息、預留與第一筆事件。衝突回滾整筆交易，重送不重複預留。業務工作流程建立子任務也走相同的事件與預留邊界。
2. **指派**。tasks 有九種內部狀態及遞增版本。running 與 cancelling 均投影為 WORKING，見[A2A 狀態對照](../../../internal/protocol/a2a/task.go)。排程原因、取消請求時間、租約、待對帳另存。V11 定義狀態約束、排隊及清除的部分索引。attempts 以 (task_id, attempt_no) 唯一，活躍嘗試每任務至多一筆。節點領件與租約欄位限受管類型，遠端以 remote_attempts 的 attempt_id 一對一參照，記錄上游版本、送件識別、送達證據、遠端 task/context 與對帳狀態。保留 dispatch_attempts 的候選評估，避免把未送出的候選計為實際執行。
3. **外部呼叫**。先提交指派與穩定送件識別，再進行網路呼叫。回報以任務版本、目前 attempt 及租約或遠端關聯核對。送達不明先對帳，禁止逾時直接改派。只有 Group 在確認未送達或執行前明確拒絕且符合政策時可重選，重新驗權及檢查額度。記錄執行開始、副作用、補件與部分交付證據，任一風險成立即停止自動改派。
4. **續行與終止**。鎖定任務核對等待類型、歸屬與目前政策，補件與補授權沿用選定成員。取消待確認期間保留原狀態。終態不可重開。以同一交易寫入狀態、已驗證成果中繼資料、結算或待對帳紀錄、事件與稽核。保留 task_charges 的 task_id 唯一性，模型用量依原收據去重。遠端用量未知採 NULL 並註明來源，禁止換算成零。晚到回報不得覆寫終態或重複扣款。

### 成果、事件與清除

| 資料 | 鍵與索引 | 寫入與讀取 |
| --- | --- | --- |
| artifacts、artifact_parts | (task_id, artifact_id)、(task_id, artifact_id, part_no) | 記錄內容型別、長度、摘要、契約驗證及保存期限。文字、結構資料、小檔可內嵌，大檔參照物件。交付時再次驗證有效政策。 |
| artifact_objects | 唯一儲存鍵，未清除資料依 (expires_at, id) 排序 | 輸入、訊息、成果與暫存內容分離。物件記錄 S、後端、本機或 S3 位置、狀態及期限。下載時驗權並產生不超過剩餘期限的短效網址，資料庫不保存簽署網址。 |
| task_events | 主鍵 (task_id, seq)，event_id 全域唯一 | 鎖定任務遞增事件序號，與狀態同交易寫入 PostgreSQL outbox。事件類型為 status 或 artifact，僅存狀態、原因、時間與識別資訊。 |
| task_subscriptions、task_deliveries | 訂閱綁定任務及主體，唯一 (subscription_id, event_id)，待送索引 (next_attempt_at, id) | 按訂閱及序號投遞，短交易領取並設定到期租約，交易外呼叫，再依租約更新結果。允許至少一次投遞，以 event_id 去重，記錄退避、死信及終止原因。 |

沿用治理事件的交易與重試模式，任務事件獨立於治理事件白名單及密鑰。持久投遞依事件序號排序。公開串流輪詢任務版本，可能略過中間事件。推播前重驗訂閱、權限及成果效期。投遞失敗不重新執行任務。第一階段不需額外 broker。

物件寫入採暫存、驗證、提交參照後才可讀。交易失敗遺留的暫存物件依期限回收。多實例須能讀取相同物件，單機檔案目錄不可假定跨主機共享。清除時先封鎖讀取、記錄待刪，再冪等刪除實體並記錄完成。失敗可重試，物件不存在也可收斂。

保存上限由平台限制，Project 預設最小保存。只留中繼資料時，交付後清除內容，未交付暫存亦設期限。限時保存到期清除，持久保存依核准政策處理。清查 tasks.input、resume_input、attempts.finish_response、agent_resource_verified_results.output、歷史、事件副本、重試資料、檔案及上游副本。保留必要歸屬、去重、計量與稽核，清除後不可從日誌或重播取得原文。

## 配額與結算不變條件

- 受理時保留適用的任務預算，指派時再保留該次嘗試的模型或上游成本。以收費項目與任務或嘗試識別碼區分兩者，禁止重複預留同一項。並行操作以固定順序鎖定適用的 Project、消費端、Key 與上游用量。若任一上限不足，不可留下部分扣款。
- V18 的實作是固定任務費，人工補登用量與結算分開。按可驗證用量計價仍受下列預算要求約束。若方案有硬預算且無法取得可執行的成本上限，預檢應阻擋發布。上游未回用量時保留未知與待對帳，不得以零元掩蓋缺口。待對帳不重複收取成功任務費。
- 僅保存中繼資料時，第一次獲授權的完整成果傳輸完成後清除暫存。單純讀取進度、提交推播或取得限時網址都不算完成下載。無法觀測直接下載完成時，改由可驗權的下載服務交付或依核准短期限回收。若業務必須跨斷線重新取得全文，發布時要求限時保存。

## B3 至 B6　驗收要求

| 批次 | 資料變更與驗收 |
| --- | --- |
| B3 協議 | 官方 Go SDK 轉接 A2A 與 MCP。MCP 協商的任務識別對應同一核心任務，進度識別限該次請求。協議重連不得新增委派。驗證跨 Project、跨使用者、舊清單、重複訊息及撤權後的拒絕行為。 |
| B4 外連治理 | 遠端版本引用直連或 Connector 路由。隔離網段以主動連入的受權連線承接。記錄路由授權、連線世代、租約及對帳期限，依 (route_id, state, next_check_at) 查待處理項。斷線或舊連線回報不重複派送。選用 OTel／OTLP，只輸出必要關聯資訊，不含憑證、內容或下載網址。 |
| B5 工作台 | 依管理權限查閱發布版本、契約差異、嘗試、事件與成本。保留 workflow_runs、workflow_steps、workflow_reports 及 V8 的 linear_definitions、linear_runs、linear_steps，驗證父子任務追查、核准、續行、取消及預算限制。 |
| B6 退場驗收 | 移除淘汰入口專用欄位、約束、索引與資料副本，逐一核對業務工作流程及管理讀取依賴。從空庫測試並行重送、投遞重試、斷線對帳、單次結算、兩種儲存後端清除及事件不可還原。Go、Python、TypeScript 各以相同用戶端替換服務驗證 A2A 與 MCP。 |

## Flyway 交付

直接在 `db/migrations/` 維護初始結構。可修改或整併已合併版本，並核對相依 SQL 與 Gateway 預期版本。以 `scripts/flyway.sh` 在空白測試庫執行 migrate、validate，再從 Flyway 範本複製測試庫。驗證版本不符時 Gateway 拒絕啟動、複合外鍵拒絕跨範圍寫入、唯一約束與部分索引符合新狀態。Go 程式及測試不執行 DDL，不做回填、雙寫、舊版重播或降版演練。
