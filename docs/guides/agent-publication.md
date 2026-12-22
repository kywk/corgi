# 發布 Agent 或 Group

依[新專案準備流程](new-project.md)確認 Workspace 與正式 Project ID。挑選目標後，在專案內固定 alias 與業務契約。

| 目標 | 覆核前確認 |
| --- | --- |
| managed | [受管節點](../../examples/managed-node/README.md)已獲授權，能力、資源版本、模型與容量可用 |
| remote | Agent Card 與介面來源可信，出口允許清單涵蓋必要端點 |
| group | 成員符合相同業務契約，優先順序與停用條件符合預期 |

提交發布版本後，由另一人核對目標、revision、影響範圍及[政策](agent-resource-policy.md)。核准後使用測試 Key 重新探索，檢查狀態與 Card，送出符合輸入契約的任務。若有[子案](subproject-consumer.md)，一併核對母案發布的可見性及同名覆寫。Agent 與 Group 的 `published` 表示目前是否已發布，`publicationRevision` 是已發布或待發布的版本，送審時的 `revision` 要填這個值。`enabled` 只控制是否分派新任務，與發布狀態無關。

停用後再次驗證無法送件，即使消費端仍保存原本的 Card。
