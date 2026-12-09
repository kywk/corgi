# 開工介面與資料設計

以下為擬議介面。正式路由及 schema 由 P0 加入[既有 HTTP 契約](../../../contracts/agent-resources-v1.md)與 OpenAPI；現有資源發布維持獨立。

## 儲存、寫入及授權

政策主鍵為平台 resource_id。不可變 revision 保存基準、Project 例外、資源固定版本、適用條件、硬性限制及執行要求。未發布草稿保存 base_revision、draft_version；Project 選擇以 (project_id, resource_id) 唯一，綁定觀察到的政策版本與自身選擇版本。另存緊急封鎖紀錄、任務解析快照、每次 attempt 的載入及步驟證據。建立政策與快照反向索引供影響分析與取消作業。Project 自有資源無平台政策寫入介面。

| 擬議介面 | 權限與語意 |
| --- | --- |
| GET／PUT 平台資源下的 policy/draft | 平台管理；整份候選設定以預期草稿版本更新。GET policy 讀取已發布版。 |
| POST policy/draft/preflight、approve、reject；POST policy/publish | 重用現行發布角色與雙人覆核機制，批准綁定草稿、影響摘要與基準版本。發布變更權限或執行要求需具名平台管理者，批准者與作者不同。 |
| GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/effective-agent-resources | 依 Project 授權分頁；傳回可見名稱、用途、政策、固定版本、Project 選擇、生效原因與可行操作。條件式資源標示適用對象。 |
| PUT 同集合下的 {resource_id}/selection | Project 管理者或有權平台管理者；提交 selection、expected_policy_revision、expected_selection_version、reason，沿用 Project 授權。 |
| POST policy/emergency-disable | 具名平台管理者可立即封鎖，提交 Project 範圍、原因與操作鍵，記錄稽核並可查逐目標進度；恢復須發布經覆核的新政策。 |

草稿範例：基準為 blocked；Project A 的例外為 required、resource_revision 3、適用所有能力、要求 load；Project B 的例外為 default_on、resource_revision 2。Project A 的選擇寫入應回衝突；Project B 傳 off 成功後預覽顯示停用。另一 Project 查詢該資源沿用不可見回應。允許狀態代碼為 blocked、optional、default_on、required；Project 選擇為 inherit、on、off。輸入超限或重複 Project 直接拒絕。

發布、緊急操作及步驟回報需冪等，同鍵異內容拒絕。發布時交易內重驗影響、角色與資源版本。送件在同一交易取得最新生效政策、Project 選擇及 Agent 分配，再保存快照。緊急封鎖與 claim／finish 使用同一交易序列化邊界；外部副作用採可重送取消事件。跨範圍不可見回 404，缺少可見範圍的操作權回 403，競爭或政策衝突回 409 與穩定原因碼。既有任務重送沿用原結果並重新授權。

## 解析與執行交接

預覽、發布檢查及實際送件共用伺服端解析器。輸入包含 Project、Workspace、Agent、能力、任務類型與各層固定引用。輸出含每項來源、是否強制、固定版本、政策版本、選擇原因、區段順序、有效硬限制、節點需求與必要步驟。強制項先按平台設定順序排列，同序以穩定 ID 排序；其餘沿用既有合成順序。相同輸入必須得到相同 digest。舊快照標記既有格式，不倒填虛構政策。

擴充現行 Worker manifest 協商，加上政策格式版本、分層指令、執行需求與證據格式。節點需同時滿足部署方核准能力與 runtime 宣告。必要步驟的完成證據綁定 task、attempt、lease、步驟版本、輸入與輸出 digest；重試不可借用他次證據。交付前由 Gateway 驗證全部必要步驟及實際輸出。舊 Worker 只接不需要新保證的工作；不相容時保留等待原因，禁止靜默降級。
