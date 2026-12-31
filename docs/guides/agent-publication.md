# 發布 Agent 或 Group

[English](../en/guides/agent-publication.md) | 繁體中文

依[新專案準備流程](new-project.md)確認 Workspace 與正式 Project ID。挑選目標後，在專案內固定 alias 與業務契約。

| 目標 | 覆核前確認 |
| --- | --- |
| outbound Agent | 已核發憑證並以 [corgi-bridge](upstream-agent-integration.md) 連線，能力與容量可用 |
| direct Agent | Agent Card 與介面來源可信，出口允許清單涵蓋必要端點 |
| group | 成員符合相同業務契約，優先順序與停用條件符合預期 |

提交發布版本後，由另一人核對目標、revision、影響範圍及[掛載的 Skill 與 Harness](agent-resources.md)。核准後使用測試 Key 重新探索，檢查狀態與 Card，送出符合輸入契約的任務。若有[子案](subproject-consumer.md)，一併核對母案發布的可見性及同名覆寫。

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

## 上游 Agent Card 改變時

有 Card 網址的直連 Agent 發布後，Gateway 會[定期比對](../../contracts/remote-agents.md#agent-card-比對)它目前公布的 Card 與核准版本。管理台顯示「Card 與核准版本不同」時：

1. 在 Agent 詳情的「執行狀態」查看不同的欄位，向上游確認變更是否符合預期。
2. 符合預期時，到「設定」勾選「儲存時重新讀取 Agent Card」並儲存，再送交覆核。Card 需要認證時，須重新輸入上游憑證。
3. 不符預期時，申請停用這個 Agent。比對只提醒，不會自動停止派工。

停用後再次驗證無法送件，即使消費端仍保存原本的 Card。
