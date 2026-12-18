# 消費端設定與使用指南

首次接入請依[新專案設定指南](new-project.md)建立服務身分與執行資源。使用子專案時，只在母案申請與核准需求。子案沿用來源身分，以 discover 取得當地配給，不另送 Manifest。見[下游服務改接](subproject-consumer.md)。

可從[三語可執行範例](../../examples/consumer-registration/README.md)開始，先驗證 Manifest，再選擇申請或載入管理員匯出的配給。身分、憑證、送件與串流另見[消費端串接指南](consumer-integration.md)。

## 先選一條接入路徑

| 你手上的資料 | 作法 | 啟動後先看 |
| --- | --- | --- |
| 管理者已匯出的設定 | 下載 [Consumer Manifest 範例](../requirements/consumer-registration/fixtures/export.json)，正式使用請換成管理者提供的檔案 | 身分、Project 及配給版本是否一致 |
| 空 Project 和開放申請權限 | 從[三個 Agent、五個 Skill](../requirements/consumer-registration/fixtures/first.yaml)開始，儲存為 corgi.yaml，改成自己的 Project 與需求 | 待審項目及相依阻擋原因 |
| 僅有 Project 和探索權限 | 連線選項指定 projects，讀取可見配給 | 可見的 Agent 及實際能力 |

請管理者提供 Gateway 位址、Access Client、Project 與最小權限 Key。將 CORGI_ENDPOINT 與 CORGI_API_KEY 從部署設定和祕密管理服務注入後端，勿寫入前端、Manifest、命令列或紀錄。正式匯出檔不可自行改成其他環境的配給。

## 離線檢查

先以 [Go](../../sdks/go/README.md)、[Java](../../sdks/java/README.md) 或 [Node.js](../../sdks/node/README.md) 的 validate 方法載入同一份設定。離線驗證不需 API Key。首次宣告樣本的 manifestHash 應為 `sha256:f7ea2b636c3507efc6e252bb0596673c3d885fe7f0a2d69905a03716dbcc7fae`。此摘要供比對，無法代替管理核准。

## 自行定義資源

```yaml
manifestVersion: "1.0"
project: accounting
namespace: erp
skills:
  - name: invoice-validation
    file: ./skills/invoice-validation.md
harnesses:
  - name: accounting-policy
    content: "僅使用本次授權的資料。"
agents:
  - name: invoice-reviewer
    requiredSkills: [erp.invoice-validation]
    harnesses: [erp.accounting-policy]
```

將檢查指令寫入設定檔同層的 skills/invoice-validation.md。正文保留換行，連空白改變都可能產生新版本。可將 file 換成 content，不可兩者並用。首次註冊須等管理者核准命名空間、資源與配給。核准後心跳會自動更新。

## 比對與提交

先設定 endpoint、apiKey 和 Manifest 檔案路徑。首次申請需 requestAgent 與 registerSkill，包含 Harness 時另需 registerHarness。只有探索可見配給或使用 hybrid 才需 discover。

| SDK | 只比對 | 明確申請 |
| --- | --- | --- |
| Go | `corgi.Plan(ctx, opts)` | `corgi.Register(ctx, opts)` |
| Java | `Corgi.plan(options)` | `Corgi.register(options)` |
| Node.js | `await Corgi.plan(options)` | `await Corgi.register(options)` |

比對只送索引，檢查回傳的 Project、Access Client、missing 及逐項狀態。明確申請會再次比對，只補上缺少的正文。空專案首次提交 first.yaml 預期收到一個 registrationId 和九個待審項目，含一個 Namespace、五個 Skill 及三個需求。以相同憑證呼叫 `GET /v1/projects/{project}/registrations/{registrationId}` 追蹤結果。背景連線使用 auto 自動補送，正式環境使用 verify-only 只比對。請勿將正文、憑證或完整握手回應寫入日誌。

## 審核與交付設定

使用具名管理者工作階段，在指定 Project 開啟註冊審核中心。控制面路徑及權限見[管理操作](../requirements/consumer-registration/interfaces.md#管理路由矩陣)。

1. 對照 Access Client、申請原文、變更摘要與相依清單。首次使用命名空間時，指定擁有者與可提交的 Client。將要處理的項目轉為審核中。
2. 檢視候選是否符合每項必要條件。缺少 Skill、工具授權或版本不相容時先補配置。逐項選定候選及版本，核對當前專案政策版本後試跑。試跑不會派送業務任務。
3. 核准 Agent 時先決定離線是否可排隊。預設 require-online 要求有合格成員在線。若工作允許延後，而且已設好排隊上限，可指定 allow-queue。派工政策會隨配給版本固定，兩位覆核者須選擇相同政策。 檢查通過的證據與 expiresAt。證據預設有效 24 小時，候選、政策、相依或必要案例改變後須重新驗證。高風險變更由另一位有效指派者覆核。回應為 second_review_required 時，以新 revision 交給第二位覆核者。
4. 啟用時逐項核對結果。以首次範例為例，先處理 erp、erp.read、erp.check 和 invoice-reader，其餘需求可繼續待審。若收到 409，重讀項目及版本後再決策。
5. 交付時選取 Access Client 及所需配給版本。使用預設 consumer 匯出檔，另行注入相同 Client 的執行 Key。development 格式可能包含正文，另驗 resource.export。以 plan 確認配給與版本相符且 missing 為空。
6. 標準 A2A 或 MCP 需另以 set_default 指定啟用版。換版前先使用 clear_default 清除既有預設。停用會清除指定，重新啟用後要再次指定。原生 SDK 一律帶入配給與版本。

重試同一次管理操作時沿用 operationId 及完整內容。修改決策請用新的 operationId。發現資源問題時先檢閱受影響的 Client、配給與任務，區分一般停用、正常退役與不可逆的緊急撤銷。

審核詳情會依 Access Client、Project、配給與版本顯示四態。先看是否已啟用，再確認在線證據、能否送件與能否立即執行。最後送件時間和個體數依授權顯示，欄位缺少時不可推定為零。緊急撤銷共用資源前先核對受影響的配給，撤銷後追蹤排隊取消、執行中止及未成功中止的紀錄。

匯出時 Gateway 會保存這份宣告的摘要索引。正式環境請原樣載入，無須再註冊。編輯宣告可能改變摘要，請重新比對與送審。匯出檔不含金鑰，也無法把配給轉移到別的 Client。

## 啟動、等待與送件

以下為 Node.js 用法。整個後端共用長生命週期的 Client，在服務結束時關閉。Go 與 Java 的方法對照見 [SDK 規格](../requirements/consumer-registration/sdk.md)。

```typescript
const client = Corgi.connect({
  endpoint: process.env.CORGI_ENDPOINT,
  apiKey: process.env.CORGI_API_KEY,
  manifest: "./corgi.yaml",
  registration: "auto"
});
try {
  const agent = client.project("accounting").agent("invoice-reviewer");
  if (!await agent.waitUntilAvailable({timeout: 30000})) {
    return agent.status();
  }
  const { task } = await agent.send({invoice: "範例發票"});
  return task;
} finally {
  await client.close();
}
```

以上為一次性工作函式的內容。真實輸入須符合該配給契約。可排隊時用 waitUntilAvailable，需要立即執行條件時用 waitUntilReady。兩者均不保證送件一定成功。以 status() 讀取詳細原因；isOnline() 為 false 時先區分 offline 和 unknown。預設每 10 秒更新，可主動 refresh()。

## 心跳、斷線與換版

每個程序重用一個 Client。每個 Project 預設 10 秒更新一次，前景可選 5 秒，背景可選 30 秒。排程含抖動，並遵守服務端最短間隔（秒）。主動更新會共用進行中的請求。只比對設定時用 plan，結束程序前關閉 Client。

- 連線暫時失敗時，讀最後有效的狀態。在線證據最長 30 秒，底層證據先過期就提早改為 unknown。快照超過 90 秒時停止送件。304 不延長原證據。
- 忙碌仍可在線。只要 available 為真就能送件，若業務不能等待則需檢查 ready。驗權失敗或明確撤銷時立即停止使用原配給。
- 同名新舊版本並行時分輪查詢，分別保存各版證據。新版本等待審核時，舊版本仍須有有效授權。恢復連線不會重送業務請求。
- 僅宣告資源、沒有 Agent 的 Project 以唯讀握手重驗。實例觀測與排錯見[串接指南](consumer-integration.md)。

## CI/CD 與正式環境

在儲存庫根目錄執行 `go build -o corgi ./cmd/corgi`，將產生的執行檔放進 CI 的 PATH。參考[命令列指南](../../cmd/corgi/README.md)設定 CORGI_ENDPOINT 與 CORGI_API_KEY。驗證時可以省略憑證。線上操作限定 HTTPS，請由機密管理服務注入 Key，不要把 Key 放入命令列或 Manifest。

用註冊專用 Key 在設定檔所在目錄依序執行下列目標命令。先檢視 plan，再決定提交。正式服務使用同一 Access Client 下僅有執行所需權限的 Key，改設 registration 為 verify-only。

```sh
corgi manifest validate
corgi manifest plan
corgi manifest register
corgi manifest status
corgi agent wait invoice-reviewer --timeout 60s
```

以 --json 取得[自動化輸出與結束碼](../requirements/consumer-registration/sdk.md#cli-契約)。register 回 0 可代表申請已受理，部署前請另以 agent wait 檢查。wait 預設等待可送件，需立即執行時加 --ready。

應用程式可以明確呼叫 reloadManifest()。預設持續使用有效舊版，顯示 desired 與 active 的差異，核准並啟用後切換。新程序若只要求新版，待審期間不可用。先驗新版再退役舊版。

| 徵象 | 處理 |
| --- | --- |
| access_client_mismatch | 核對匯出檔與憑證歸屬，請管理者重新匯出 |
| pending_review、unassigned | 到審核中心查申請或配給，避免重複送審 |
| changes_requested、rejected | 讀取意見，修正內容後再提交 |
| capacity_busy、queue_only | 依業務選擇排隊或稍候，不能自行放寬政策 |
| status_expired、unknown | 確認 Gateway 連線，等待新證據 |
| version_mismatch、resource_revoked | 停止以該版本送件，查明管理決策，勿自動降版重送 |
| 401、403 | 分別檢查憑證有效性、Project 及操作授權，診斷只提供追蹤碼 |
