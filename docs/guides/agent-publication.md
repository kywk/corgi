# 發布 Agent 或 Group

依[新專案準備流程](new-project.md)確認 Workspace 與正式 Project ID。挑選目標後，在專案內固定 alias 與業務契約。

| 目標 | 覆核前確認 |
| --- | --- |
| managed | [受管節點](../../examples/managed-node/README.md)已獲授權，能力、資源版本、模型與容量可用 |
| remote | Agent Card 與介面來源可信，出口允許清單涵蓋必要端點 |
| group | 成員符合相同業務契約，優先順序與停用條件符合預期 |

提交發布版本後，由另一人核對目標、revision、影響範圍及[政策](agent-resource-policy.md)。核准後使用測試 Key 重新探索，檢查狀態與 Card，送出符合輸入契約的任務。若有[子案](subproject-consumer.md)，一併核對母案發布的可見性及同名覆寫。

Agent 與 Group 以三個欄位表示發布狀態：

| 欄位 | 意義 |
| --- | --- |
| `published` | 用戶端目前能否使用這個別名 |
| `publicationRevision` | 用戶端目前使用的版本。從未核准過時固定為 1，請以 `published` 判斷能否使用 |
| `publishableRevision` | 可以送審的新版本。沒有待發布的變更時省略 |

- 發布新版本時，送審的 `revision` 填 `publishableRevision`，`action` 填 `publish`。停用或重新啟用時填 `publicationRevision`。
- 送審後又改了設定，原申請就過期。核准過期申請會回 409，只能退回後重新送審。
- 群組成員、成員順序或成員內容改變時，群組會產生新版本。核准前，用戶端沿用原版本的成員與順序。
- 已發布的直連 Agent 改了連線位址後，別名會暫停服務（探索的 `status` 為 `paused`），直到新版本核准。只改名稱或容量不影響服務。
- 別名已被同專案的另一個 Agent 或 Group 使用時，建立會回 409。

`enabled` 只控制是否分派新任務，與發布狀態無關。

停用後再次驗證無法送件，即使消費端仍保存原本的 Card。
