# 下游服務改接子專案

先依[新專案設定](new-project.md)確認一般案或母案。兩者共用 HTTP v1 與握手 1.0。先取得[部署人員](../../deploy/README.md)交付的 **Git SHA、HTTPS 基底（含前綴）、來源 Workspace、母案正式 ID 或 Slug、Access Client、核准的需求名稱與輸入輸出範例**。由祕密管理工具注入新核發的母案 Key。切勿把管理憑證、節點權杖或 Provider 金鑰交給消費端。

## 選定同版 SDK

在本機取得已核對的 SDK 提交。預設與 Gateway 同版，若僅更新 Gateway，依[部署流程](../../deploy/README.md)記錄相容性與實際版本。核對 `git rev-parse HEAD`。套件版號和 SNAPSHOT 可能在不同提交重複，請在下游建置紀錄保存 SHA 及產物摘要。不要假設套件已發布到公共登錄站。以下三種方式擇一。

### Go

在下游 Go module 根目錄設定 CORGI_SRC 為 Corgi 原始碼的絕對路徑。Go SDK 使用獨立模組。加入實際 import 後再執行 tidy。以下方式供本機或 CI 同步簽出兩個專案使用，不要提交個人絕對路徑。

```sh
go mod edit -replace="github.com/whippet/corgi/sdks/go=$CORGI_SRC/sdks/go"
go mod edit -require=github.com/whippet/corgi/sdks/go@v0.0.0
go mod tidy
go list -m github.com/whippet/corgi/sdks/go
go test ./...
```

執行端匯入 `github.com/whippet/corgi/sdks/go`。依 [Go SDK](../../sdks/go/README.md#子專案建立查詢與執行)建立 NewSubprojectClient，呼叫 Open 時傳外部 ID，釋放時呼叫 Close。

### Java

從 Corgi 根目錄用 JDK 17 以上執行 `mvn -f sdks/java/pom.xml install`。在同一個 Maven 本機儲存庫的下游 pom.xml 加入以下相依套件。CI 請在同一個隔離的 Maven 儲存庫先建 SDK，再建服務，避免重用其他提交的 SNAPSHOT。保留傳遞相依套件。

```xml
<dependency>
  <groupId>com.whippet.corgi</groupId>
  <artifactId>corgi-sdk</artifactId>
  <version>0.1.0-SNAPSHOT</version>
</dependency>
```

以 `mvn dependency:tree -Dincludes=com.whippet.corgi:corgi-sdk` 核對。依 [Java SDK](../../sdks/java/README.md#子專案建立與查詢)呼叫 project.openSubproject，使用 try-with-resources 釋放。

### Node.js

SDK 支援 Node.js 20 以上。先在 Corgi 的 sdks/node 目錄執行以下指令。封裝目錄使用新建的空目錄。

```sh
set -eu
unset CORGI_CONTRACTS_DIR
npm ci
npm run build
out=$(mktemp -d)
npm pack --pack-destination "$out"
printf '套件目錄 %s\n' "$out"
```

將產出的 tgz 放入下游專案的依賴來源，例如 vendor 目錄，執行 `npm install ./vendor/whippet-corgi-sdk-0.1.0.tgz` 與 `npm ls @whippet/corgi-sdk`。確認 lockfile 的 integrity 對應本次產物。從 `@whippet/corgi-sdk` 匯入 Corgi，依 [Node.js SDK](../../sdks/node/README.md#子專案建立與查詢)取得 parent.subprojectRef，呼叫 open 並在 finally 關閉。請勿直接引用儲存庫內的 dist 路徑。

需要一次驗證三語交付時，先在 sdks/node 執行 npm ci，再從 Corgi 根目錄執行 [scripts/check-consumer-sdks.sh](../../scripts/check-consumer-sdks.sh)。腳本建立暫存消費端，檢查 Go 模組、Java JAR 的 schema 與管理方法、npm 封裝的 ESM 和 CommonJS 入口。這項檢查不需要 Key，不會向 Gateway 送件。

## 服務端改接順序

| 步驟 | 服務端要做的事 | 驗證方式 |
| --- | --- | --- |
| 1. 選定母案 | 依[註冊指南](consumer-registration.md)在母案建立或探索需求。每個服務共用長期 Client | 核對來源身分、母案正式 ID、discover、invoke、read 與允許的目標。建立另驗 createSubproject |
| 2. 建立及找回 | 使用穩定、不含個資的業務識別碼作 externalProjectId。在同一母案內區分大小寫。持久化冪等鍵、原始建立內容、母案與子案正式 ID | 新建 201，同鍵同內容重試 200，精確查回同一子案。清單為空或 404 時先查權限，不自動另建 |
| 3. 等待配置 | 子案只用 discover 握手。當地管理員核准並啟用配給 | PENDING_CONFIGURATION 停止送件。PARTIALLY_AVAILABLE 必須再查指定需求。不得改送母案或替代 Agent |
| 4. 呼叫與取件 | 原生 API 使用子案正式 ID、當地 bindingId、bindingRevision、穩定 messageId 及符合需求的 input | 在業務交易保存任務 ID、原身分與關聯。收到任務後追蹤終態、驗證附件與收據。逾時不換 messageId 或版本盲目重送 |
| 5. 移轉及撤權 | 移轉接受後沿用原母案 Key 與子案參照，刷新狀態，待目標區重新配給後才送新件 | 舊快照不可送。封存後依原身分及現權取歷史，明拒後拒讀。Key 輪替另依[治理指南](consumer-key-governance.md)處理 |
| 6. 預算拒絕 | 依錯誤碼分流，保留 traceId。交給管理端查四層額度、幣別與費率 | 原生超限 409、缺價或異幣 403。A2A HTTP 都為 403，讀取 details 中的 reason。不得自動重送、改 Key 或停用連線 |

### 直接使用 HTTP

所有路徑都接在同一 HTTPS 基底後，保留部署前綴。服務端使用 `Authorization: Bearer <Workspace API Key>`，JSON 本文使用 `Content-Type: application/json`。以下為獨立的請求範例，請依回應替換識別碼與版本。

1. `POST /v1/projects/{parent}/subprojects`，帶 `Idempotency-Key` 及 `{"externalProjectId":"case-001","name":"測試案件"}`。透過 `GET /v1/projects/{parent}/subprojects?externalProjectId=case-001` 精確找回。
2. `POST /v1/handshake`，使用[子案握手範例](../../contracts/http-v1.md#子專案握手心跳與執行sp2)。即使 HTTP 200 仍須逐項檢查 errors。透過 `GET /v1/projects/{childId}/availability` 重新確認可用性。
3. `POST /v1/projects/{childId}/messages:send`，依[原生送件契約](../../contracts/http-v1.md#配給試跑與啟用)填入名稱和配給快照。收到 409 時先區分 agent_not_configured、版本衝突與 task_budget_exhausted。收到 403 時區分停用、暫停與 task_price_unavailable。
4. [完整 OpenAPI](../../contracts/openapi-v1.json)包含管理端 task-budgets。[消費端註冊 OpenAPI](../../contracts/openapi-consumer-registration.json)供註冊、握手及呼叫使用。管理會話與 Workspace Key 分開。另見[管理權限與預算](../../contracts/http-v1.md#任務成功費預算與彙總)及[標準 A2A](../../contracts/a2a.md)。

## 重啟後恢復任務

依[子案執行指南](consumer-integration.md#子案任務查詢取消與執行證據sp7)用原需求名與 taskId 查詢和取消，處理工具回填、回條查核與載入版本。配給更換後舊任務可能回 409。只保留中繼資料時，首次交付即保存下游需要的內容與摘要，重新連線時核對原任務、穩定的回條欄位及本地成果。

## 與下游共同驗證

先跑[三語範例](../../examples/subproject/README.md)中所選語言的單案流程，再從下游自己的業務入口測試。用可拋棄的案驗證封存與撤權。外部 ID 在封存後仍被保留。正式使用的專案不要執行破壞生命週期的測試。

以每個業務情境為一列，私下記錄兩端 Git SHA、SDK 產物、角色與動作、預期與實際結果、HTTP 狀態及錯誤碼、traceId、任務與派工次數、費用、重現方式及主責。不可保存原始權杖。請區分環境設定、下游映射、文件、SDK 和 Gateway 缺口。未驗情境單獨列出。
