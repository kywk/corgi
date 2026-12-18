# 三語共用的發票審核範例

[Go](main.go)、[Java](RegistrationDemo.java) 和 [Node.js](demo.mjs) 使用同一份 [corgi.yaml](corgi.yaml)。兩項必要需求是讀取和審核，撰寫說明為選用。五個 Skill 共用 `erp` 命名空間，`erp.check` 從同層的 [check.md](check.md) 讀取。檔尾換行也會改變摘要。

## 先驗證設定

從儲存庫根目錄執行，需要 Go 1.23 以上、JDK 17 以上、Maven、Node.js 20 以上與 npm。初次取得建置依賴可能需要網路。驗證腳本清除連線變數，使用本工作樹 SDK，在範例暫存目錄建置，不連 Gateway。

~~~sh
bash examples/consumer-registration/verify.sh
~~~

三語應分別通過下列檢查。預期摘要來自[凍結向量](../../integration/testdata/consumer-registration/cases.json)。

- 本例 YAML 展開後與 first.json 等價，摘要為 `sha256:f7ea2b636c3507efc6e252bb0596673c3d885fe7f0a2d69905a03716dbcc7fae`。
- [合成匯出檔](../../integration/testdata/consumer-registration/export.json) 固定 `ac_erp` 的 `bind_review` 第 7 版，摘要為 `sha256:cc1eb3be1689377648487183de2485126c377c4c2db4f12aff91873255935e60`。
- 只有 bindingId 而缺 bindingRevision 必須拒絕。

## 查回與取消

送件後保留原需求名與 taskId。即使管理員將 `invoice-reviewer` 配給別名不同的發布，也沿用 `invoice-reviewer` 的 Agent。查回須另授 read，取消須另授 cancel。請依[三語串接指南](../../docs/guides/consumer-integration.md)呼叫原生任務介面，取消中的任務等節點回收後再核對終態。

## 選一種語言執行

以下從儲存庫根目錄開始。三個程式皆接受「操作、Manifest 路徑」，只有 status 可再帶同專案新版路徑。初次執行保留 validate。連線前將設定和正文一起複製到私人目錄，換成實際 Project，或使用管理者匯出的 consumer 檔案。由後端注入 `CORGI_ENDPOINT`（HTTPS 基底，不含 /v1）與 `CORGI_API_KEY`（原值）。不要把憑證放進 Manifest。

~~~sh
unset GOROOT
demo="$PWD/examples/consumer-registration"
file="$demo/corgi.yaml"
mode=validate

# Go
(cd sdks/go && go run "$demo/main.go" "$mode" "$file")

# Java
cpfile=$(mktemp)
mvn -q -f sdks/java/pom.xml compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$cpfile"
java -cp "sdks/java/target/classes:$(cat "$cpfile")" "$demo/RegistrationDemo.java" "$mode" "$file"

# Node.js
(cd sdks/node && npm ci && npm run build)
node "$demo/demo.mjs" "$mode" "$file"
~~~

每次改好 mode、file 後重跑所選語言的執行命令。每次 send 都是新業務操作。

| mode | 行為與判讀 |
| --- | --- |
| validate | 本地驗證，印出 Manifest 摘要 |
| plan | 唯讀 `POST /v1/handshake`，核對正式 Project ID、Access Client、缺件數和各需求狀態。沒有背景心跳 |
| register | 重新比對，以 `POST /v1/projects/{project}/registrations` 補送缺件。開放申請的空專案初次應有一個命名空間、五個 Skill、三個需求。逐項查待審或拒絕原因 |
| status | 以 verify-only 連線，訂閱狀態、主動更新，最多等待一分鐘讓 invoice-reviewer 可送件。印出 enabled、online、available、ready、配給版本及原因，未達標回非零 |
| send | 通過同一等待後，以 `{"invoice":"範例發票"}` 送一件，印任務 ID 和狀態。先核對該版輸入契約 |

1. 註冊 Key 需 requestAgent、registerSkill，另有 Harness 才需 registerHarness。Access Client 與 Key 的授權取交集。管理者依[審核流程](../../docs/guides/consumer-registration.md#審核與交付設定)核定命名空間、資源及候選版本，試跑、核准並啟用。其他項目待審時，已啟用的需求仍可獨立使用。
2. 正式服務換同一 Access Client 下具目標 invoke 的執行 Key。匯出檔先用 plan 確認身分及版本，勿沿用合成 ID。需要探索才給 discover。connect 預設 auto 可自動補送，本例 status 和 send 明選 verify-only，不申請。
3. 原生 SDK 以需求名稱選取 Agent，送到 `POST /v1/projects/{project}/messages:send`，帶入當次有效的 bindingId 和 bindingRevision。補件需 resume、原 taskId、contextId 和配給版本，另用新 messageId。撤銷、失權或版本衝突時停止並重驗，勿換別名或改版重送。

## 心跳與換版

正式服務共用長生命週期 Client，範例在結束時解除訂閱並關閉。每個 Project 預設每 10 秒更新，realtime 5 秒、background 30 秒，受抖動及服務端下限約束。宣告需求使用 POST availability/query，探索使用 GET availability。304 不延長證據。在線證據最長 30 秒，過期為 unknown。狀態最長 90 秒，過期停止送件。明確撤銷立即失效。[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)

enabled 代表配給啟用。online 表示有在線證據，忙碌仍可在線。available 才能嘗試送件，允許排隊也需政策與快照同意。若不能等待，改用各語言的 WaitUntilReady 或 waitUntilReady，名額仍以實際派工為準。

例如 `node "$demo/demo.mjs" status "$file" "$next"`。先等現用需求可送件，再以 when-approved 載入新版，印出目前版本、期望版本和是否待審。此處只取重載當下的狀態。持續運行的宿主可保留仍有效的舊版直到新版啟用，新程序只載新版時不可自行降版。心跳恢復和換版都不重播業務。

## 標準協定與 Worker

透過 Corgi 使用 A2A 或 Project MCP 新建任務時，具 binding.manage 的管理者先為該 Access Client、Project 和發布目標指定唯一有效預設版。以具名管理工作階段送到 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/bindings/{bindingId}/actions`，替換版號與操作識別碼。

~~~json
{"operationId":"select-review-7","action":"set_default","expectedRevision":7,"reason":"指定發票審核服務版本"}
~~~

換版先對舊版 clear_default，再指定新版。停用後重啟須重新指定。沒有預設或對應不唯一時停止送件。標準封包不加原生配給欄位，OAuth 另受 scope、主體和原 Project 限制。直連外部 A2A 遵循對方契約。

[內嵌 A2A](../embedded/README.md)示範標準送件。[Worker MCP](../worker-mcp/README.md)以節點憑證領件，使用租約與 v2 資源清單，跟這裡的消費端 Manifest 1.0 分開。參見 [HTTP v1](../../contracts/http-v1.md#配給試跑與啟用)、[Go](../../sdks/go/README.md)、[Java](../../sdks/java/README.md)、[Node.js](../../sdks/node/README.md)。
