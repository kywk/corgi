# 三語 SDK 與下游串接

[介面](interfaces.md) · [心跳基線](../consumer-registration/heartbeat.md) · [驗收](acceptance.md)

狀態批查保留重複輸入與逐項錯誤，和清單一樣不建立心跳。共享排程在最後一個參照釋放後停止。撤權、封存或修訂改變時不可沿用失效快照，遲到回應不可覆蓋較新的狀態。

授權、影響預覽與批次配給由管理端呼叫。逐列檢查結果，即使 HTTP 200 仍可能部分失敗。修訂衝突先重讀，失權先恢復權限，僅失敗列重新預覽與確認。見[共用案例](../../../integration/testdata/subproject/sp3.json)。

## 同一把 Key 完成一次整合

SP1 已提供建立、精確查詢、清單及詳情，呼叫方式見[三語範例](../../../examples/subproject/README.md)。SP2 已提供同 Key 多案握手、狀態、心跳、呼叫與釋放，詳見[消費端指南](../../guides/consumer-integration.md)。SP32 提供批查、更名及封存。SP43 已提供移轉管理 API。用服務端既有 Client 選母案，不把憑證存入每個下游專案。由下游決定一個業務工作區或一個業務專案對應一個外部 ID。跨團隊移轉無須調整服務設定。

| 動作 | Go | Java | Node.js |
| --- | --- | --- | --- |
| 建立／取得 | CreateSubproject / Subproject | createSubproject / subproject | createSubproject / subproject |
| 查清單／批查 | ListSubprojects / SubprojectStatuses | listSubprojects / subprojectStatuses | listSubprojects / subprojectStatuses |
| 狀態／呼叫 | Status / Invoke | status / invoke | status / invoke |
| 更名／封存 | Rename / Archive | rename / archive | rename / archive |
| 釋放追蹤 | Close | close | close |

```ts
// 概念流程。服務首次建立業務空間時呼叫一次。
const parent = client.project("testing")
await parent.createSubproject({ externalProjectId: "WS-001", name: "結帳流程測試" })

// 服務重啟後直接選案，無須再次建立。
const child = parent.subproject("WS-001")
try {
  const snapshot = await child.status()
  const writer = snapshot.agents.find(a => a.name === "writer")
  if (writer?.available) {
    await child.invoke("writer", { input: "產生結帳測試" })
  }
} finally {
  await child.close()
}
```

即使先查可用，仍須處理送件時的拒絕。建立時 SDK 自動產生冪等鍵並沿用至本次重試結束。遇狀態未知，重啟後以原外部 ID 查詢，不另造 ID。更名與封存送預期 revision，版本衝突先取最新狀態，不自動覆寫。

## 狀態計算

先檢查身分與可見範圍，失權回錯誤並清掉可用快照。以下由上而下判斷，計數只含當前身分可見的需求。

| 狀態 | 條件 |
| --- | --- |
| ARCHIVED | 子案已封存 |
| SUSPENDED | 母案或子案暫停 |
| AVAILABLE | 需求數大於零且全部能接新件 |
| PARTIALLY_AVAILABLE | 至少一項能接新件，其餘受阻 |
| PENDING_CONFIGURATION | 沒有需求，或全部仍待配給、核准、啟用或補件 |
| UNAVAILABLE | 其餘零可用情況，例如已啟用但無可用資源且不可排隊 |

摘要分開列出總數、已配置數與可用數。個別項目沿用現行派工與排隊政策。未配置、停用、失權不能排隊。資料過期或失聯沿用連線證據狀態，不冒充資源離線。SDK 錯誤保留 HTTP code、業務 code、外部 ID、需求與重試指示。

## 連線生命週期

建立回摘要，清單、批查及單純取得參照不新增心跳。主動開啟或首次使用才握手，以身分、Key 範圍及正式 ID 共用排程。管理員異動經原有預設 10 秒心跳或主動查詢取得，304 不延長證據。移轉使舊修訂失效，遲到回應不能蓋過新歸屬。最後一個使用者釋放時停止排程與訂閱，保留伺服器配置。重啟、關閉、輪替、並行查詢與取消須有三語共用測試。

## 原連線的狀態更新

三語消費端沿用母案、外部 ID 和 Key。待決時仍由來源執行。接受後主動更新或等候共用心跳，待配置時可查不可送。目標重新核准並啟用後，依個別需求可用性恢復呼叫。不得自動重送業務請求。

Gateway 以 availability_offset 累積前期版本，計入當地與不同區的母案可用性修訂。舊查詢與心跳不得覆蓋較新證據。管理端另提供清單、預覽、申請、接受、拒絕及取消，消費端無須管理憑證。見[共用測資](../../../integration/testdata/subproject/sp4.json)。

## SP61 管理端

Go 使用 GetTaskBudget／PutTaskBudget，Java 與 Node.js 使用 getTaskBudget／putTaskBudget。金額是最小貨幣單位字串。管理會話與消費端分離。預算拒絕不改變連線或自動重送。見[錯誤處理與各語範例](../../guides/consumer-integration.md#任務成功費達上限時sp6)。

## SP7 重啟與讀回

[三語方法與拒絕處理](../../guides/consumer-integration.md#子案任務查詢取消與執行證據sp7)及[共用測資](../../../integration/testdata/subproject/sp7.json)。以相同母案 Key 譜系重新開啟子案，保留原需求名與 taskId 即可操作。Go 使用 InvokeStream，Java 與 Node.js 使用 streamMessage。消費端執行工具預設不宣告。回條應原樣傳回，保留 RFC 3339 時間字串精度。
