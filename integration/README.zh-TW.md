# Corgi v2 整合驗證

[English](README.md) | 繁體中文

在儲存庫根目錄執行。需要 Go 1.27.5（含 race detector 與 C 編譯器）、JDK 17 以上、Maven、Node.js 22.12 以上與 npm。首次執行需能下載相依套件，並允許測試在本機回送位址開啟連線。

```sh
bash integration/run.sh
```

設定 `GATEWAY_TEST_DATABASE_URL` 後，`go test -race ./cmd/corgi-gateway -run TestV1Isolation` 會用隔離 PostgreSQL 驗證子案建立、同一把 Key 探索與 A2A 送件、母案節點領取與完成、收據驗證及跨案拒絕。

腳本遇到失敗會立即停止。可依最後一個階段單獨重跑。

| 階段 | 根目錄指令 | 驗證範圍 |
| --- | --- | --- |
| 對外契約 | `go test -race ./contracts/...` | OpenAPI 3.1 版本、元件引用、控制面與探索路由的 operationId 和成功狀態碼。另以實際處理器驗證 A2A 1.0 名片的兩種傳輸與未公開目標拒絕，以及 MCP Streamable HTTP 協商與工具探索。 |
| Go 服務 | `go test -race ./internal/... ./cmd/...` | Gateway、協定、命令與執行環境 |
| Go SDK | `(cd sdks/go && go test -race ./...)` | 獨立 Go 模組 |
| Java SDK | `(cd sdks/java && mvn -B test)` | Maven 測試 |
| Node.js SDK | `(cd sdks/node && npm test)` | Node 內建測試 |
| UI | `(cd ui && npm ci --no-audit --no-fund && npm run build)` | 依鎖定檔重裝相依套件，建置共用元件、管理台與 starter |

v2 仍使用 [openapi-v1.json](../contracts/openapi-v1.json)。測試比對 [控制面路由](../internal/controlplane/contract.json)，未執行完整 OpenAPI 元規格驗證。

## 另行執行的環境驗證

未設定 `GATEWAY_TEST_DATABASE_URL` 時，需要 PostgreSQL 的測試會略過。若要在隔離環境驗證資料庫與服務啟停，準備 Docker 和 Flyway 後執行 `bash integration/gateway-v1.sh`。腳本建立暫時的 PostgreSQL 與 Redis，從空庫執行 Flyway migrate、validate，再以範本執行 Go 測試並檢查四種 Gateway 模式。

使用本機 Docker Unix socket，預設在 `~/workspace/tests/corgi/gateway-v1` 建立獨立子目錄，可用 `GATEWAY_TEST_ROOT` 選擇其他測試目錄。腳本確認兩個資料目錄都是本輪 bind mount，結束時停止容器並刪除子目錄。共享 Redis 案例會停止已受理但尚未回覆的 Gateway 子程序，由存活副本按原鍵查件，再測試同鍵重播、衝突及名額限制。另以連線故障驗證 PostgreSQL 與 Redis 中斷時的拒絕及恢復。測試範圍見 [W6 驗收紀錄](../docs/requirements/ai-performance/w6.md)。

[跨語言互通](agent-gateway/interop/README.zh-TW.md)可獨立驗證。

## 部署後的消費端驗收

使用測試帳號及合成資料。從管理台核對各產品的 Workspace、Project、Access Client 與發布別名。將實機版本、帳號來源和錄影保存在版本庫外的私人目錄。

1. 以產品實際使用的金鑰執行 [REST 探索](../docs/guides/consumer-integration.md)，確認預期別名可用。用同一把金鑰查詢未授權的另一個工作區專案，應回傳 403 或 404，且不揭露資源。使用子案時，分開記錄執行子案和提供發布的母案。
2. 登入後開始錄影。從產品前臺提交一筆可辨識的合成需求，核對 Gateway 任務的專案、別名、執行節點及終態。串流中斷時依任務 ID 查詢原任務，避免重複送件。
3. 檢查產品是否採用回傳結果。腳本須實際執行並檢查斷言，客服回答須與核准的知識來源一致，小工具須可預覽、修訂、儲存且重載後仍可用。若有啟用執行回條，依[驗簽流程](../contracts/a2a.md#離線驗證執行回條)確認。
4. 分列直接呼叫、前臺操作及替代登入的驗收範圍。若任務已完成但前臺失敗，優先比對回傳欄位、應用程式驗證結果和請求逾時。保留必要的時間與錯誤碼，排除憑證、對話原文和個資。

## W1 本地首次派工

依[執行架構](../docs/architecture/execution.md)建立隔離的空庫與 Flyway 範本，再設定測試用 GATEWAY_TEST_DATABASE_URL。執行下列案例時核對沒有 SKIP。只驗合成負載，不接真實模型。

```sh
go test -race -count=1 -v ./internal/scheduler ./internal/dataplane/a2a -run '^(TestInitialConcurrent|TestAttemptLeaseFence|TestInitialReplayDoesNotReserveOrWakeAgain)$'
```

雙連線池的競爭、失去一個連線池後的同鍵重試、內容衝突及跨租戶隔離使用真實 PostgreSQL。續租與回收驗證舊代次和錯誤發布專案被拒、失敗的終態交易不留下成果或回條。計費與喚醒次數另以測試替身斷言。現有 interop 每次採新鍵，只用於正常互通。

## W2 按鍵接手與三語互通

使用 W1 的隔離 PostgreSQL 範本，從庫根目錄執行。請先將 TMPDIR 設為專用工作區，將 JAVA_HOME 設為 JDK 17 以上，並備妥 Go、Node.js 和 Maven。

```bash
set -eu
: "${GATEWAY_TEST_DATABASE_URL:?isolated test database required}"
classes=$(mktemp -d "$TMPDIR/recovery.XXXXXXXX")
jars=$(mvn -q -f sdks/java/pom.xml dependency:build-classpath -DincludeScope=compile -Dmdep.outputFile=/dev/stdout)
export CORGI_TEST_JAVA_CLASSPATH="$classes:$jars"
javac --release 17 -cp "$jars" -d "$classes" sdks/java/src/main/java/com/whippet/corgi/sdk/*.java examples/consumer-a2a/Main.java
go test -race -count=1 -v ./cmd/corgi-gateway ./internal/scheduler -run '^(TestGatewaySeam2And3E2E|TestSupplementTransaction)$'
```

Gateway 測試用受管 Agent 完成補件，核對首次與補件的兩個鍵指向同一任務、未知鍵回空、回條有效且帳務筆數不變。設定上述 classpath 後，輸出必須包括 recover-go、recover-node 與 recover-java 三個通過項目。未設定時僅跑內建 Go 查件。測試採程式內 HTTP 服務及合成 Agent，不涵蓋站點網路或真實模型。

### 跨程序查件與撤權

上述 Gateway 測試完成受管任務並關閉原 HTTP 服務後，以另一個資料面程序和新的連線池讀取同一個 PostgreSQL。沿用控制面探索出的名片路徑，僅替換隔離測試的隨機監聽位址。核對首送與補件皆可查回同一任務、未知鍵無結果，撤銷原金鑰後再次查件應拒絕。測試憑證只透過子程序的標準輸入傳遞。

此案例涵蓋已完成任務的換程序讀取。仍需另驗執行中斷電、異機接手、共用物件儲存及 Redis 故障。

## W4 上游與單件隔離

[執行端驗證](performance/README.zh-TW.md)包括角色與代次、結構化輸出及降級、逐件與預熱比較。Gateway 與模型可用合成資料獨立測量。實際切換仍需雙副本驗收。

Gateway 的 TestGatewaySeam2And3E2E 另驗證 Outbound 取消後的 stop/v1。測試在合成子程序仍回應、已退出但槽位仍上鎖、槽位已可重取三階段，交叉核對 GetTask 與 messageId 查回，並檢查錯誤任務、過早時間與重送。

`integration/gateway-v1.sh` 會建置 Bridge 並執行 `TestGatewaySeam2And3E2E/supervised`。單獨重驗時將 `CORGI_TEST_BRIDGE_BINARY` 設為測試目錄內的 Bridge 執行檔絕對路徑，沿用隔離 PostgreSQL、Redis 與上述三語設定。確認派工本身沒有領件證明、真實 stdio 宿主收到取消、子程序仍存活時 ClaimSlot 失敗、退出後取得完整 stop/v1 且只能重取一次。另以 `TestHoldSurvivesLostCancelAndHeartbeat` 驗證重連補送及心跳上限。這些案例未驗證實站宿主的程序群組清理。
