# 多專案開關如何影響 SDK 送件

> B5／PA51 已由[子專案 Q1–Q41](../subproject/spec.md) 接手。實作與驗收依[新工作包](../subproject/kickoff.md)，本頁其餘批次維持原範圍。

[三語 SDK 操作與重載](../consumer-registration/sdk.md) · [心跳狀態機與時限](../consumer-registration/heartbeat.md) · [開關驗收](acceptance.md)

同一個 Client 連線 A、B 兩個 Project。兩邊都有名為 X 的需求，各有獨立的配給 ID 與版本。A 另有 Y。以下假設起初都已核准、啟用且可送件。

| 管理操作 | A 的新送件 | B 的新送件 |
| --- | --- | --- |
| 關閉 A 中 X 對應的 Agent | X 受阻，Y 照常 | X 照常 |
| 暫停 A | X、Y 都受阻，保留原開關及配給版本 | X 照常 |
| 恢復 A | X 仍受阻，Y 通過重驗後可送件 | X 照常 |
| 撤銷共用 Key | 全部受阻 | 全部受阻 |

Gateway 在變更提交後立即對新工作驗權。SDK 收到明確拒絕或狀態過期後在本機阻擋。恢復同步只更新狀態並通知宿主，不重送先前的工作。重試與續行固定原 Project 和配給版本。

每個正式 Project 獨立排程，預設每 10 秒更新。失聯時在線證據最長 30 秒，到期轉為 unknown。可用性快照最長 90 秒，期間仍須符合核准的派工政策。等待可送件看 `available`，等待立即執行看 `ready`。整體等待只涵蓋必要需求，逾時或取消等待不停止心跳。

子專案的六種狀態、連線與操作見[三語 SDK 設計](../subproject/sdk.md)。
