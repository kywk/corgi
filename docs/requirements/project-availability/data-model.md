# 授權、啟停與交易設計

> B5／PA51 已由[子專案 Q1–Q41](../subproject/spec.md) 接手。實作與驗收依[新工作包](../subproject/kickoff.md)，本頁其餘批次維持原範圍。

[V1](../../../db/migrations/V1__baseline.sql) 建立 Workspace 譜系和憑證版本，[V10](../../../db/migrations/V10__agent_gateway.sql) 建立逐專案授權與發布關聯。以空庫執行 Flyway，詳見[驗證紀錄](verification.md)。

## B1 持久化邊界

[Access Client 與配給](../consumer-registration/data-model.md)跨 Key 保留註冊及核准版本。每次存取依 Client 與 Key 的權限交集驗證，任務與成本仍按譜系及主體隔離。

| 資料 | 識別與約束 | 寫入原則 |
| --- | --- | --- |
| Workspace | `workspace_id`，增加非負遞增 `availability_revision` | 只追蹤影響授權及可用性的設定變更，與發布內容版號分開 |
| `gateway_projects` | 保留複合主鍵 `(workspace_id,id)`。系統產生 `prj_` 加 UUID，選填 `slug` 按 Workspace 建部分唯一索引 | ID 不可改。空值用 NULL，Slug 限 3–63 碼、符合 `^[a-z0-9]+(-[a-z0-9]+)*$`。ID 的底線排除與 Slug 衝突。修改 Slug 同交易生效，不保留別名 |
| Key 譜系 | `(workspace_id,lineage_id)`，每次新核發產生不可改綁的譜系 | 保存名稱、說明、環境、負責人與團隊。審核、停用與治理依此範圍追蹤 |
| `gateway_keys` | 每次核發或輪替一列，憑證 ID 唯一，`token_hash` 全域唯一，前一把 Key 限同 Workspace 同譜系 | 保存遮罩、到期、最後使用、撤銷與輪替重疊期限。移除單一 Project 及 consumer 外鍵。只在成功交付時顯示一次明文 |
| `gateway_consumers` | 保留獨立 consumer ID，Key 來源新增譜系外鍵。同一 `(workspace_id,lineage_id,project_id)` 唯一，另以 `(workspace_id,project_id)` 外鍵限制專案範圍 | 每個 Key 譜系與 Project 一列授權，重用 `enabled/actions/targets`，增加 `create_subproject`，預設 false。OAuth 來源不綁 Key 譜系。停權保留原綁定 |
| 身分與工作 | service principal 依 Workspace、Project、consumer 固定。對話、任務、檔案及冪等紀錄沿用各自範圍 | 先以 token 解析譜系，再以選定專案解析 consumer。不得只憑 Key、Slug 或別名查工作。輪替不改變現有 consumer 與任務歸屬 |
| `gateway_publications` | 別名唯一改為 `(workspace_id,project_id,alias)`，保留發布 ID、不可變版本與成員快照 | 查詢、路由、快取、唯一衝突及測試都須帶專案範圍。Agent 與 Group 共用專案內的別名空間 |

核發至少選一個啟用的專案。撤權後即使沒有有效授權也必須能拒絕所有存取。取消存取同時清除建立權。操作與發布目標清單只套用於該專案，萬用字元亦同。新增反查索引 `(workspace_id,project_id,lineage_id)` 供停用影響清單使用。

核對所有以 `consumer_id = lineage_id` 或 Key 帶 Project 為前提的 SQL。尤其 [V14 推播](../../../db/migrations/V14__push.sql) 的訂閱外鍵及傳送檢查要同時綁定憑證譜系、專案授權與目的地，撤權後不可繼續推送。同步核對 V11–V18 的任務、事件、工作流及收據關聯，保留原有逐專案隔離。

## B1 啟停寫入與 B2 執行一致性

1. Project 的 `status` 為唯一生命週期來源。啟用映射至 active，停用映射至 suspended，archived 不可恢復。封存只取消該 Project 的授權，禁止撤銷整把跨專案 Key。
2. 以 Project 加發布別名解析目前版本的 Agent 或 Group。營運開關與發布審核、版本快照分開保存，依 Workspace、Project、目標種類與實體 ID 唯一。停用 Agent 後，直接呼叫與 Group 選員均須排除它。停用 Group 不更改成員開關。恢復時重新檢查原發布與授權條件，不得藉機上架未核准版本。
3. 管理寫入先驗證具名操作者與作用域，鎖定 Workspace 修訂列，比對請求 `revision`。舊版回 409。以固定順序鎖定相關專案及目標，在同一交易更新開關、遞增修訂、寫入操作者、範圍、前後值及時間。任一失敗一併回滾。相同設定不重複產生異動。
4. Key 撤銷、授權異動、發布切換、成員與上游授權變更均須納入受影響的修訂範圍。跨 Workspace 操作按 ID 排序取鎖。到期條件每次依伺服器時間判斷，不能只依修訂值判定仍可用。
5. 狀態查詢在一致快照讀取修訂、權限、配給版本與發布狀態。新送件或產生新工作的續行，在受理交易以共享鎖核對適用開關及有效授權，通過才寫入工作及派工依據，對外 I/O 在提交後進行。停用先提交時，後取得鎖的請求必須拒絕。已接受工作依[配給治理](../consumer-registration/governance.md)處理，不跨專案改送。
6. 讀取 Key 與專案授權的所有入口都須重驗。握手結果、本機快取或前次成功的授權不構成後續請求的許可。單一發布停用不改寫專案與其他發布設定。

## B5 子專案擴充

母子關係須能跨 Workspace 保留。建立時鎖母專案，檢查其非子專案、可用、呼叫者具建立權、未達上限。保存母專案下唯一的外部識別碼、獨立的內部 ID 與建立者 Access Client。區分經母專案取得的存取關係、獨立授權與目標工作區拒絕，避免輪替後失權或母專案撤權後仍可沿用舊關係。建立、冪等紀錄與初始查詢授權須一致，重送前核對授權與請求摘要，同鍵不同內容回 409。子專案沿用需求，初始無可執行配給。母專案停用只影響有效狀態，不覆蓋子專案開關。此批不處理預算。

## 建庫與驗證

依 [Flyway 規範](../../../db/README.md) 直接修改初始結構與相依 SQL，從空庫執行 migrate、validate，並從 Flyway 範本複製測試庫。驗證同名跨專案成功、同專案重複拒絕、跨 Workspace 外鍵拒絕、輪替後任務隔離、授權撤回、雙管理員同版競寫、停用與送件競爭。不得以資料回填或測試手寫 DDL 解決相依問題。
