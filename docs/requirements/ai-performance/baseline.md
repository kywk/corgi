# W0 契約清冊與重播格式

[任務](tasks.md) · [驗收](acceptance.md)

五庫均以文件提交後的程式為對照組。各案測試用固定輸入及離線替身，實際執行紀錄另存私人目錄。

| 專案 | 版本 | W0 負責卡 |
|---|---|---|
| Corgi | 38b46c85 | G00、G01、G02 |
| Whippet | 9406820 | WP-01，未包含其他工作樹的 returnImmediately 修正 |
| Laddi | dda3a4b | LA-36 |
| CP 後端 | b0028849f | CPH-00 |
| CP Web | 750479fb | CFW-00 |

## 共用離線交換格式 v1

一行一個 JSON 物件，每行代表一次操作。時間均為相對操作開始的毫秒，禁止絕對時間和真實識別。各案可用自有量測器，匯出時轉成此格式。例子只示範計算。

```json
{"schema":1,"service":"whippet","version":"9406820","trace":"00000001","group":"warm","outcome":"ok","elapsedMs":20000,"clockErrorMs":0,"spans":[{"stage":"model","startMs":2000,"endMs":12000},{"stage":"policy","startMs":10000,"endMs":14000}],"tokens":35,"repeatGets":2}
```

- service 為 corgi、whippet、laddi、cp、cp-web。version 為 7–40 位小寫 Git 雜湊，trace 為 8–32 位小寫十六進位合成識別，單次匯入同服務同版本不得重複。
- group 為 cold、warm、takeover、fault。outcome 為 ok、timeout、error、unknown。每種負載獨立匯入。tokens、repeatGets 是可選非負整數，未量測省略。失敗嘗試用量也計入。
- spans 僅放關鍵路徑上可證明的區間。stage 可為 model、policy、business、test、accept、ready、claim、dispatch、receipt、commit、paint。相同時鐘 clockErrorMs 為 0。無法對時、缺必要觀測時用 null 表示 clockErrorMs 或 spans，不能當作零。已知無外呼時 spans 可為空陣列。禁止夾帶任意欄位或原始業務內容。
- 例中兩段交集 2000 ms，只扣聯集 12000 ms，剩餘 8000 ms。business、test 僅計算純編排時額外扣除。負值、越界、逆序拒收。各階段有觀測才列數據，計時不確定與超時均不得判定通過。

## 送件與接手判準

1. 以 Workspace、Project、Client、Tenant 限定操作鍵。先保存穩定的 messageId，再送出。G22 須驗同鍵同內容回原任務，同鍵異內容拒絕，異租戶不可讀取原任務。別名、動作、補件目標及輸入須納入內容比對。
2. 已知 taskId 時按原身分查詢，未終止才續訂。補件沿用 taskId、contextId，另建穩定 messageId。驗證取消後晚到的補件與重複補件都不能再次生效。
3. 尚無 taskId 且回應遺失時，保留待確認與對帳責任。查無、撤權、逾期都不能證明未受理。G22 需提供可區分的結果、保存期限與能力宣告；期限不可短於重送與對帳窗口，未解決操作不得自動清除。
4. 成果、回條與本次範圍、任務、摘要必須一致。撤權或驗證失敗不得發布。離線替身通過僅表示契約可重播。

## 現況與待補能力

| 邊界 | 原始碼可確認的現況 | 交接 |
|---|---|---|
| Gateway 本地派工 | [Send](../../../internal/dataplane/a2a/dispatch.go) 將 messageId 送入路由，但 submitOutbound 只傳任務、輸入及需求給 [Submit](../../../internal/scheduler/task.go)。未指定任務編號時重新產生。基線表 scheduler_task_idempotency 未接入此路徑 | G10 建立原子保留、內容衝突及代次檢查。G22 才能宣告依鍵回查。遠端轉送另驗 |
| Go、Java、Node.js SDK | [三語指南](../../guides/consumer-integration.md) 的送件、串流送件、已知 ID 查件與取消、JWKS 和驗簽可用。補件須自行建請求。未找到三語公開的原 Task 續訂或 messageId 查件介面 | G22 不得用第二次串流送件代替續訂。另驗保存期、取消競爭、越權及逾期 |
| Whippet | 驗簽與輪詢、逾期補掃可用。其他工作樹修改了長任務送件模式，不能混用基準 | WP-02、03 補代次、依鍵追查與逾時案例，WP-04 比較輪詢與喚醒 |
| Laddi | 送件鍵隨機，查件依賴程序狀態。既有流程未證明驗簽與跨副本接手 | LA-37、38 保留輪次及遠端識別，驗回條後才採用結果 |
| CP 後端 | 現行 Redis 狀態與兩次探索，沒有可靠持久化的遠端 Task ID。讀取狀態可能寫入。單一 MongoDB seed 無法證明多數確認或故障切換 | CPH-01 先驗多數寫入、主節點切換及輪次唯一索引，失敗時禁止宣告 HA。CPH-02 補查件、取消及驗簽 |
| CP Web | 定時查詢並在瀏覽器執行業務取數 | CFW-01、02、03 驗同鍵、重接和後端接管，確認不重複呼叫 |

### 證據邊界

[離線重播](../../../integration/performance/README.md) 的 echo 與 REST 介面各有獨立基準。前者含查件與驗證，後者計算 HTTP 介面處理。兩者都不涵蓋實際資料庫和跨主機等待，不可合併作為持久受理 P95。真實多副本故障及正式模型仍待後續批次。未實測的同鍵衝突、重複補件、過期對帳都保留為待驗反例。
