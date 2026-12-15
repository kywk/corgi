# 下游指南｜Web 後端優先

[系統規格](spec.md) · [欄位與認證](interfaces.md) · [驗收](acceptance.md)

啟動時設定 `GATEWAY_PUBLIC_BASE_URL`，內嵌使用 `Config.PublicBaseURL`。未設定時不掛載公開目錄、別名與 MCP。依[消費端授權](../../../contracts/agent-consumers.md)及[發布契約](../../../contracts/a2a.md)配置服務或委派身分。

## 先選擇呼叫邊界

```mermaid
flowchart LR
    Browser[互動式前端] -->|產品登入、訊息| Host[產品 Web 後端]
    Host -.->|產品事件、畫面狀態| Browser
    Host -->|A2A HTTP+JSON| G[Gateway]
    G -.->|SSE 或任務結果| Host
    Agent[獲授權的 AI Agent] -->|A2A 委派| G
    Agent -->|MCP 工具呼叫| G
    G --> Target[已發布的 Agent 或 Group]
```

| 呼叫者與需要 | 建議 | 取捨 |
| --- | --- | --- |
| 客服、教室或 Whippet 類產品的 Web 後端，負責送件、等待、補件與取消 | [A2A HTTP+JSON，第 11 節](https://a2a-protocol.org/latest/specification/) | 普通 HTTP 客戶端即可使用。仍要處理 Message、Task、Artifact，SDK 可選。 |
| 前端需要產品對話、真人接手、審批或報告畫面 | 產品自有 API，可用 SSE 或 WebSocket。需要跨框架 UI 事件時評估 [AG-UI](https://docs.ag-ui.com/introduction) | 產品控制使用者體驗與會話。Corgi 不持有瀏覽器登入狀態。 |
| 其他 Agent 委派完整工作，或探索可用工具 | 依 Card 選擇 A2A HTTP+JSON 或 JSON-RPC，工具宿主使用 [MCP](https://modelcontextprotocol.io/specification/latest) | 由用戶端協商能力，兩種協議都不擴大 Project 權限。 |
| 只需要模型生成、工具回合、模型串流 | [Open Responses](https://www.openresponses.org/) 或 [Responses API](https://developers.openai.com/api/docs/guides/tools) | 適合模型呼叫。把發布目標假裝成模型會混淆委派、覆核、補件與成本責任，本輪不新增此入口。 |
| 只要求固定領域 JSON 的短呼叫 | 由產品後端提供具業務語意的 REST／OpenAPI，內部呼叫 A2A 等待模式 | 下游畫面可只看到答案。若多個宿主仍有相同缺口，先列出無法用標準表達的行為，再評估新增 Gateway 契約。 |

[A2A 術語](https://a2a-protocol.org/latest/specification/agent-card/)允許應用程式發起委派。採用理由是現有任務語意與可攜性，沒有假定各家支援程度相同。HTTP+JSON 與 JSON-RPC 是兩種綁定，共用一套業務契約。OpenAPI 可描述 HTTP 路徑及產生用戶端，不能取代跨服務的語意約定。

## Web 後端最短路徑

1. 管理者完成 Workspace、Project、消費端與發布設定，交付完整 Card URL、服務認證設定、核准的輸入輸出 Schema 及範例。單一固定目標也可直接配置已核准的 HTTP 基底。無需先查私有目錄。
2. 產品後端驗證登入、權限與輸入，將業務操作 ID 對應至唯一 messageId。從名片選擇 `protocolBinding=HTTP+JSON` 的 URL，保留部署前綴。在下列範例中基底為 `https://gateway.example.invalid/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/notes-summary/http`。
3. 以一般 HTTP 函式庫送出以下內容。這是等待模式，若需立即回傳則加上同層的 `configuration.returnImmediately=true`。

```http
POST /v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/notes-summary/http/message:send HTTP/1.1
Host: gateway.example.invalid
Authorization: Bearer <access_token>
A2A-Version: 1.0
Content-Type: application/a2a+json
Accept: application/a2a+json

{"message":{"messageId":"msg-01","role":"ROLE_USER","parts":[{"data":{"text":"請整理會議紀錄"}}]}}
```

4. Corgi 對已受理的工作回傳 Task。送件回應讀 `task.id` 與 `task.status.state`；查詢 `GET /tasks/{id}` 相對於同一基底，直接讀回 Task。HTTP 200 表示該次協議請求成功，仍須判斷任務狀態。
5. 完成後依契約選取 `artifacts[].parts[].data` 或其他核准內容，驗證後轉為產品回應。不得直接透傳原始歷史、內部識別碼、權杖或帶機密的下載連結。一般 A2A 用戶端另須能處理其他服務直接回 Message 的情況。

## 互動與斷線

| 動作 | Web 後端責任 |
| --- | --- |
| 即時對話 | `POST /message:stream` 接收 SSE，按事件型別處理初始 task、狀態與成果更新。依 artifactId 及 append 語意組合片段。嚴格 JSON 契約只顯示進度，完成驗證才顯示答案。 |
| 補件與補授權 | INPUT_REQUIRED 時在同一目標用新 messageId、原 taskId 與 contextId 送補件。AUTH_REQUIRED 走受信任的授權流程，不把權杖填入對話。終態後追問另建任務。 |
| 前端重新整理 | 後端先驗證會話擁有者，讀取原任務，未終止時可 `POST /tasks/{id}:subscribe`。以最新快照校正畫面，不依賴無限事件重播。瀏覽器關閉不等於取消。 |
| 送件回應遺失 | 沿用同一業務操作與 messageId 重試 Corgi，不另建任務。切換其他供應商前驗證去重承諾，無保證時先查證。 |
| 使用者按停止 | 驗證權限後 `POST /tasks/{id}:cancel`，直到收到終態才顯示結果。權限撤銷後清除進度與可下載欄位。 |
| 資料到期 | 產品顯示內容已到期。僅存中繼資料的 Project 不承諾重播全文，不能為還原畫面自動再執行一次。 |

**服務身分的隔離限制**。共用服務權杖只能讓 Gateway 識別該服務。產品後端必須保存「租戶、登入者、產品對話、發布目標、contextId、taskId」的授權關聯，每次讀取、重新訂閱、取消與取件均查核，不接受前端任填任務 ID。需要 Gateway 獨立執行使用者隔離時，採用企業 IdP 委派的使用者權杖。不得將服務 Key 或上游權杖送入瀏覽器。

## 兩條產品驗收旅程

- **智慧客服**。兩名使用者同時對話，一人補件，另一人猜測任務 ID。驗證越權被拒、客服輸出經業務 Schema 與允許清單檢查、真人接手交由產品處理。對照[客服範例](../../../examples/customer-assistant/README.md)。
- **Whippet 類服務**。對話啟動長任務，關閉前端並重啟後端，重新登入查回進度。保留產品負責的核准、取消、報告關聯與回呼授權。服務若同時提供 Worker，使用獨立節點憑證。先以合成宿主驗收，實際外部產品另列環境驗證。

## 可重跑範例

[客服與報告宿主](../../../examples/customer-assistant/README.md)示範產品登入與重連。[三語用戶端](../../../integration/agent-gateway/interop/README.md)分別以 HTTP+JSON、JSON-RPC 與 MCP 驗證固定 echo 契約。參考服務只涵蓋該子集，跨綁定重送、代理串流及完整權限矩陣另依 AT-14、18、27 驗證。

若 Web 後端需要開箱即用的 A2A 1.0 HTTP+JSON 探索、固定 `messageId` 冪等重試、SSE 串流、補件、大檔簽章下載、OAuth 自動續期與獨立的消費端管理面註冊客戶端，可使用官方三語 SDK：[Go](../../../sdks/go/README.md)、[Java](../../../sdks/java/README.md)、[Node.js](../../../sdks/node/README.md)（設計取捨見 [ADR-0007](../../adr/0007-web-consumer-sdks.md)）。
