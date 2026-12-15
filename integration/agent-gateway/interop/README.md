# EG17 雙向替換驗收

從本目錄執行。用戶端只用標準函式庫與 Bearer 權杖，無須安裝 SDK、連資料庫或讀取管理 API。建議使用 Go 1.27.5（最低 1.23）、Python 3.13、Node 22.23.2。Node 直接執行可移除型別的 TypeScript。腳本紀錄執行版本、三份程式與固定輸入的 SHA-256，任一斷言失敗即停止。

## AT-24、29 下游

```sh
unset GOROOT
export GOCACHE="$(mktemp -d /private/tmp/eg17a.XXXXXXXX)" GOPROXY=off
./run.sh reference
```

腳本在回送位址啟動獨立 Python 服務，產生三個暫時的合成 Bearer 值，結束時停止服務。參考服務以記憶體對應已知權杖與任務擁有者，僅支援本案例的協議子集。要讓參考服務也使用測試 IdP 發出的權杖，可注入下表的三個值並單獨執行 `python3 -B reference.py`，取標準輸出首行為基底。它會比對完整權杖，簽章、效期與 grant 驗證由實際 OAuth 環境另驗。

| 必填環境變數 | 獨立服務（相對基底） | 真實 runner 注入值 |
| --- | --- | --- |
| `HTTP_URL` | `/http` | 已發布的 HTTP+JSON 完整基底，如 `$BASE/v1/projects/$PROJECT_ID/agents/echo/http` |
| `CARD_URL` | `/.well-known/agent-card.json` | 如 `$BASE/v1/projects/$PROJECT_ID/agents/echo/.well-known/agent-card.json` |
| `MCP_URL` | `/mcp` | 如 `$BASE/v1/projects/$PROJECT_ID/mcp` |
| `WEB_TOKEN` | Web 後端 | Web 消費端的 client_credentials |
| `SERVICE_TOKEN` | Agent 服務 | 另一個已登錄 Agent 消費端的 client_credentials |
| `DELEGATED_TOKEN` | Agent 委派 | 同一 Agent 的 authorization_code，使用者 sub 不同於 client_id |

`BASE` 為含部署前綴的 Gateway 公開基底，`PROJECT_ID` 使用實際發布的正式專案 ID。設定三個完整 URL 與三個純權杖值（不加 Bearer 前綴），使用相同程式重跑。公開基底可含部署前綴，名片宣告的 JSONRPC 須與名片同源。限用可信 HTTPS 或隔離測試回送位址，不跟隨重新導向。使用私有測試 CA 時，將其加入三種執行環境的信任庫。

```sh
export HTTP_URL="$BASE/v1/projects/$PROJECT_ID/agents/echo/http" CARD_URL="$BASE/v1/projects/$PROJECT_ID/agents/echo/.well-known/agent-card.json" MCP_URL="$BASE/v1/projects/$PROJECT_ID/mcp"
./run.sh clients
```

Go、Python、TypeScript 每種語言各送五筆成功任務，均使用 `{"text":"hello"}`，嚴格核對 `{"result":"hello"}`。每次 A2A 建立使用新 messageId，避免重跑命中舊結果。

- Web 只走 A2A 1.0 HTTP+JSON 的 `message:send` 與 `GET tasks/{id}`。
- Agent 兩種身分各自從名片選取 A2A 1.0 JSONRPC，執行 SendMessage 與 GetTask。雙方都須能讀自己的完成成果。Agent 讀 Web 任務須回 -32001，Web 讀 Agent 任務須回 HTTP 404。
- Agent 兩種身分各用 MCP 2026-07-28 無狀態 Streamable HTTP，從 tools/list 找到 echo，呼叫 tools/call 取得 structuredContent。未發布的 absent 須回 -32602。可讀 JSON 與 SSE，不宣告 Tasks 擴充。

## 本機 Corgi 受管 echo

從儲存庫根目錄執行。先設定 `GATEWAY_TEST_DATABASE_URL` 指向具 CREATEDB 權限的 PostgreSQL 測試環境，沿用 Gateway 測試的 Flyway 範本設定。一般 Go 測試預設略過此案例。

```sh
unset GOROOT
export GOCACHE="$(mktemp -d /private/tmp/eg17b.XXXXXXXX)" GOPROXY=off
CORGI_TEST_INTEROP=1 go test ./internal/gateway -run '^TestPostgresAgentGatewayInterop$' -count=1 -v
```

測試建立隔離資料庫、暫存成果目錄與 HTTPS Gateway。Web 與 Agent 使用不同的 OAuth client，測試端以臨時 RSA 金鑰簽署兩個服務權杖及一個委派權杖。下游網址、權杖與程式固定，依序發布受管 Worker、Go 和 Python 遠端成員。每輪核對 15 筆實際派送、工具與別名，再驗證不相容輸出遭拒且發布版不變。各上游只接受各自的憑證。外部 IdP 核發與金鑰輪替需另驗。

## AT-25 上游與真實 runner

由主代理準備隔離資料庫、OAuth 驗證器、成果儲存與派送循環。將兩個消費端綁定同一 Project，均啟用 echo 的 discover、invoke、read，權杖 scope 也須涵蓋這三項。使用 [contract.json](contract.json) 作為發布與各成員的同一份契約。保留成果供送件後查詢。固定一個 Group、別名 echo、工具名 echo，每版僅有一位生效成員，不發布 absent。

1. 先用受管 echo 成員跑 `./run.sh clients`。記錄名片介面、工具 Schema、實際執行成員與成功任務數。
2. 分別啟動下列兩個行程，各自注入獨立的 `UPSTREAM_TOKEN`、測試憑證 `TLS_CERT` 與私鑰 `TLS_KEY` 檔案路徑。預設監聽 127.0.0.1 隨機埠，首行輸出本機基底。憑證 SAN 須涵蓋該位址。可設 `PORT` 固定埠，或由 TLS 代理終止加密並設 `PUBLIC_URL` 指定對外 HTTPS 基底，代理須移除部署前綴。Go 回傳 Message，Python 回傳已完成 Task，兩者都使用結構化 data part。

   ```sh
   GO111MODULE=off go build -o "$GOCACHE/echo-go" upstream/main.go
   "$GOCACHE/echo-go"
   # 另一行程
   python3 -B reference.py upstream
   ```

3. 各以獨立成員 ID 登錄 `<HTTPS 基底>/.well-known/agent-card.json`，僅允許 `<HTTPS 基底>/http`。設定 direct、至少 30 秒逾時、成本政策、專用憑證參照及信任測試 CA 的 HTTP client。探索與送件均由上游 Transport 加入該成員的 Bearer，禁止轉送下游權杖。同步、覆核、授權及分配後，依序改用 Go、Python 成員並重新發布，每次維持原六個變數執行 `./run.sh clients`。
4. 由 runner 比較各版入口、工具 Schema、用戶端與輸入摘要，核對管理面每輪 15 筆成功任務的實際成員。另以不相容的輸出 Schema（例如必填欄改成 number）嘗試替換，確認預檢或發布拒絕、正式版未變。這些管理面與資料庫斷言不由公開用戶端執行。

替換下游服務時只更動表列六個設定，替換上游時不更動任何下游設定。證據只保留版本、摘要、差異欄位名與各組結果。參考服務通過不能單獨作為真實 OAuth、資料庫或發布驗收結果。
