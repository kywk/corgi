# RC1 起凍結 v1 契約與 Flyway V1

RC1 之前，API、SDK 與資料庫結構可以直接修改。RC1 起，v1 的 REST、A2A Extension、Outbound 帧、事件與三語 SDK 只做相容的變更，Flyway V1 不再修改，結構調整一律新增 V2、V3 等版本檔。

凍結前先收斂：契約只保留已經實作並測過的操作與欄位。尚未實作的能力移出契約，之後再新增。新增屬於相容變更，先留著不能用的操作，日後反而無法修正它的形狀。

## Considered Options

- **先發布 RC1，契約之後再整理。** 目前有 50 個操作沒有實作、16 種事件從未發出。凍結這份契約，等於承諾一套不存在的行為。不採用。
- **把缺少的操作全部補完再凍結。** 其中多數屬於平台資源庫與政策，設計依附已移除的產品流程，照做會凍結沒有使用者驗證過的形狀。不採用。
- **不凍結資料庫，部署時重建。** 開發階段可行，有正式資料後就不行。不採用。

## Consequences

- 相容的變更包括新增操作、新增選填的請求欄位、新增回應欄位。移除或改名、把選填改為必填、縮小允許值、改變既有錯誤碼的意義都不相容，需要另開 v2 路徑或新的 Extension URI。
- 消費端必須忽略不認得的回應欄位與列舉值。三語 SDK 依此實作並測試。
- 例外：RC1 發布前將 Go SDK 的模組路徑改為實際儲存庫 `github.com/kywk/corgi/sdks/go`。舊路徑沒有對應的儲存庫，未曾能直接取得。公開型別與行為不變，之後不再更改路徑。
- `contracts/baseline/` 保存凍結時的 OpenAPI、環境變數名稱與 V1 摘要。測試比對現行檔案，不相容的變更會讓 CI 失敗。
- 新的 Flyway 版本檔必須讓上一版 Gateway 照常運作。Gateway 因此接受比自己新的資料庫版本，只拒絕較舊的版本。滾動升級與退回舊映像都不必還原資料庫，代價是移除欄位要分成兩個版本完成。
- RC1 之前建立的資料庫無法直接升級，需要重建或另做一次性轉換。
- 已發布的 Flyway 版本檔出錯時，以下一個版本檔修正，不回頭修改。

## SDK 版本與相容承諾

三語 SDK 維持既有公開呼叫方式、回傳型別、預設值與可觀察的錯誤語意。Go 模組獨立編號。以已發布的 `sdks/go/v0.1.0` 為下限，後續支援 v1 的同路徑版本（含 v0 系列）都遵守本承諾。即使最小版本選擇因其他相依而升版，既有程式仍應可編譯。Go 1.26.0 是 v0.1.x 的最低版本。非相容調整須保留原入口，另開介面或主版本。

維持套件名、公開型別、具名欄位與 JSON 對應、既有可比較性、函式及方法簽章（含接收者與可變參數）、常數值與錯誤辨識方式。請用具名欄位建構結構。一般可新增選填欄位，但 `AgentResource` 已有消費端直接做結構轉型，欄位順序、數量與型別也固定。下表列出 Go SDK 必須維持相容的介面。方法未標型別時屬於 `*Client`。

| 用途與 Go 介面 | 維持的行為 |
| --- | --- |
| `NewClient`、`Client.HTTPClient/Timeout/CardKeys`、`Object` | 保留基底路徑並加 /v1。使用注入的傳輸與 context，不跟隨重新導向。預設 30 秒，0 交由 context 控制。Object 仍是以字串為鍵的 map，巢狀物件解為 map[string]any |
| `ListAgents`、`GetAgent`、`AgentResult.Data/ETag/NotModified`、`AgentPage.Items/NextCursor` | 保留分頁、條件查詢與 304 語意。忽略未知回應欄位 |
| `Agent.Alias/Kind/Status/CardURL/BusinessContractSchema/Resources`、`AgentResource.Kind/Slug/Name/Revision` | 保留未知種類與狀態字串、原始契約 JSON 與資源版本。以別名與名片網址核對同一 Gateway、專案及 /http/v1 目的地 |
| `ListSubprojects`、`CreateSubproject` | 保留 externalProjectId 篩選、cursor、subprojects 與 nextCursor，以及子案 id、parentProjectId、externalProjectId、name、status。建立帶 Idempotency-Key，送出後失聯不自動重送 |
| `FetchJWKS`、`JWKS.Keys`（JWK）、`GetCard`、`ErrUnverifiedCard` | 提供原始名片。CardKeys 為 nil 時略過驗證，非 nil 時未通過須可用 errors.Is 辨識，空集合也拒絕 |
| `SendMessageRaw`、`GetTaskRaw`、`CancelTaskRaw`、`OutputData`、`VerifyReceipt`、`ReceiptURI` | 保留回覆與成果 data 原始 JSON，使用任務 ID、公鑰及成果核對回條。送件及取消不自動重送 |
| `StreamMessage`、`SubscribeToTask`、`EventStream.NextRaw` | 訂閱沿用原任務。SSE 只交付空行結束的完整事件，多行 data 以換行連接，不自動重送或重新訂閱 |
| `RecoverTask` | 以原 messageId 查回，無須再讀名片。未回應 recovery/v1 時報錯，查無為 nil, nil，仍屬結果不明 |
| `ResourcesURI`、`UsageURI`、`ReportedUsage`、`TaskUsage.InputTokens/OutputTokens/EstimatedCost/Currency` | 保留擴充識別與回報值。缺少的 token 數為 nil，金額為十進位字串，保留幣別，不管理預算 |
| `StopURI`、`ConfirmedStop` | 核對取消狀態、任務、嘗試、Agent 與取消、停止、釋放時間順序。只有取消狀態不足以證明釋放 |

原有 `contracts/baseline/` 僅涵蓋 OpenAPI、環境變數與遷移檔摘要。根模組執行 `go test -count=1 -race ./contracts/... ./internal/platform/config`，其中 [Go 比對](../../contracts/go_sdk_test.go)另以[已發布樣本](../../contracts/testdata/go-sdk-v0.1.0.txt)檢查本地巢狀模組。樣本取自 v0.1.0 的編譯匯出資料，只要求原項目仍存在，發布時才為新增介面擴充基準。不得以重寫舊樣本排除失敗。

介面比對無法判定實作語意，也不檢查 Java、Node.js 的公開宣告。另在 sdks/go、sdks/java、sdks/node 分別執行 `go test -race ./...`、`mvn test`、`npm test`。對照[串接指南](../guides/consumer-integration.md)檢查三語的名片、原始成果、回條、查回、串流、停止與用量案例。Go 的傳輸注入與結構轉型屬語言特有約定。
