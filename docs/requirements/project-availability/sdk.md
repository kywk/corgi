# 三語 SDK 狀態機與公開操作

[需求](spec.md) · [HTTP 契約](interfaces.md) · [驗收](acceptance.md)

## 使用情境

以下為 Node.js 用法。三語共用測試資料，實際串接見[消費端指南](../../guides/consumer-integration.md)。

```typescript
const client = Corgi.connect({
  endpoint, apiKey, projects: ["hr-service", "finance"]
});
const hr = client.project("hr-service");
const hiring = hr.agent("recruitment");
const unsubscribe = client.on("agent.statusChanged", observeChange);

async function handle(message: string) {
  if (!hr.isAvailable()) return reportUnavailable(hr.status());
  if (!hiring.isAvailable()) return reportUnavailable(hiring.status());
  try {
    return await hiring.send(message);
  } catch (error) {
    // 查詢與送件間可能剛好停用，仍須處理 Gateway 拒絕。
    if (error instanceof ProjectUnavailableError) return reportUnavailable(hr.status());
    if (error instanceof AgentUnavailableError) return reportUnavailable(hiring.status());
    throw error;
  }
}

// 僅在宿主結束服務時執行
async function shutdown() {
  unsubscribe();
  await client.close();
}
```

| 用途 | Go | Java | Node.js |
| --- | --- | --- | --- |
| 非阻塞建立 | Connect(ctx, options) | Corgi.connect(options) | Corgi.connect(options) |
| 本機選擇 | Project(ref)、Agent(alias) | project(ref)、agent(alias) | project(ref)、agent(alias) |
| 加入未設定的專案 | Projects().Open(ctx, ref) | projects().open(ref) | projects.open(ref) |
| 狀態與等待 | IsAvailable、Status、WaitUntilReady(ctx) | isAvailable、status、waitUntilReady(Duration) | isAvailable、status、waitUntilReady({timeout}) |
| 訂閱與關閉 | Subscribe、Close | subscribe、close | on、close |

入口先驗證位址、非空 Key 與至少一個專案。格式錯誤立即拒絕，網路與個別授權失敗由狀態呈現。只設定一個專案才有預設值，加入第二個不同專案後須明確選擇。未設定的參照不觸發隱性握手，應使用 open。Project、Agent、Group 物件可在握手中取得，Group 使用相同的 agent(alias) 入口。

## 狀態與更新

每個 Client 隔離憑證。首次握手前以輸入參照暫存，回應後以 Workspace、正式 Project ID 合併 ID 與 Slug 指向的同一個狀態。已綁定物件不因 Slug 改名而改指其他專案。目標再依專案內別名區分。關閉時取消計時器與進行中的狀態查詢，釋放等待者，重複關閉安全。

| 條件 | 專案狀態 | 作用與恢復 |
| --- | --- | --- |
| 建立物件、發出握手 | INITIALIZING → HANDSHAKING | 不送業務請求。獲授權後立即讀取第一份狀態 |
| 有效且啟用的專案快照 | AVAILABLE | 無目標或全部目標停用仍保持可用。等待專案不保證指定 Agent 可用 |
| 專案暫停 | SUSPENDED | 所有目標立即不可用，保留自身設定。繼續查詢 |
| 缺少有效快照或快照過期 | UNAVAILABLE | 阻擋新工作，背景恢復檢查成功才開放 |
| 專案權限拒絕或共用 Key 無效 | UNAUTHORIZED | 單一拒絕只失效該專案，可顯式 open 重驗。Key 無效影響全部，須更新憑證。不可循環重送遭拒的操作 |
| 收到可信的封存狀態 | ARCHIVED | 停止輪詢。若僅收到不可見錯誤，按未授權處理，不能猜測封存 |
| Client 關閉 | CLOSED | 終止等待與通知，忽略已發出請求的遲到結果 |

Agent 與 Group 不會反向改變 Project。上層不允許呼叫時，目標回報不可用及上層原因。上層可用時，目標必須有有效的授權快照、開關啟用且具備執行條件。Group 至少須有一位合格成員。已知別名缺少狀態時先回不可用。未獲 discover 的已知別名在取得物件後由背景定期精確查詢，狀態讀取本身不發送請求。

## 排程與競爭

1. 各專案背景握手與狀態更新互不等待。每個專案合併重複檢查，等待特定物件逾時只取消該等待者。不得全域串行輪詢，慢專案不得占住其他專案的更新。
2. 正常 30 秒更新，單次 5 秒逾時。暫時失敗時依 5、10、20、40、60 秒上限再次檢查，遵守較長的 Retry-After。成功後恢復正常週期。背景排程不疊加一般傳輸重試。禁止因背景成功而重送先前遭拒的業務請求。
3. 以單調時鐘計算最近成功確認時間，預設有效 90 秒。短暫錯誤只在有效期內沿用舊結果。到期或 Key 到期時，即使計時器尚未執行，本機查詢和送件也必須回報不可用。各週期與有效期可設定為正數。
4. 依 Client 世代、專案、請求序號及伺服器 revision 排除過期結果。已知停用或撤權時使較早送出的查詢失效。相同 revision 的新查詢仍可更新時間與有效狀態。原子替換該專案的快照，不把另一專案較高的 revision 當成本專案版本。
5. 立即套用明確拒絕。目標停用只失效該目標及依賴它的群組判斷。已知不可用時送件回傳具類型的專案或目標錯誤，業務 HTTP 次數為零。新呼叫不可因 429、任務不存在或單次推論失敗而永久關閉目標。
6. 狀態更新完成後，針對實際變化依序通知 Project、受影響的目標。事件含 projectId、適用時的 alias、前後狀態、reason、revision 與觀測時間。相同狀態不重複通知，訂閱者可取消，回呼錯誤不得停止其他專案。不得記錄憑證、輸入內容或其他 Key 的目標。
