# 國高中數學與理化教室

學生網站只呼叫同源教室 API。Python 後端使用標準函式庫與服務 Bearer，依 [A2A 1.0 HTTP+JSON](../../docs/requirements/agent-gateway/downstream.md) 呼叫單一已核准的發布目標。請先確認 Gateway 已掛載該介面，並從 Agent Card 複製完整的 HTTP+JSON URL，保留部署前綴。

先為服務 Key 所屬的 Access Client、教室 Project 與教學別名[指定唯一有效預設配給](../consumer-registration/README.md#標準協定與-worker)。更換獨立身分後須重新確認配給。三種送件模式皆使用標準 A2A 封包。

## 啟動網站

使用 Python 3.10 以上版本。先將服務憑證放在僅後端可讀的 STEM_STATE_DIR/project.key。自訂 CA 才需設定 GATEWAY_CA_FILE。

~~~sh
export STEM_A2A_URL=https://gateway.example.invalid/corgi/v1/projects/stem-demo/agents/stem-demo-tutor/http
export STEM_STATE_DIR="$HOME/.local/share/corgi-stem-demo"
export STEM_MODE=immediate
python3 -B examples/stem-demo/site/server.py
~~~

開啟 http://127.0.0.1:8787 。使用 Compose 時，把 project.key 放在掛載的私人 state 目錄，並設定 STEM_ORIGIN、STEM_A2A_URL 和 CLASSROOM_NETWORK。部署請使用 HTTPS。

### 送件及驗收

每次切換 STEM_MODE 後重啟後端，再送出新題目。三種模式都使用 A2A-Version 1.0，JSON 請求使用 application/a2a+json。

| STEM_MODE | 預期行為 |
| --- | --- |
| immediate（預設） | POST message:send 帶 configuration.returnImmediately=true，取得 task 後以 GET tasks/{id} 查詢。對長任務按「停止解題」會呼叫 POST tasks/{id}:cancel，持續確認直到終態。 |
| wait | POST message:send 省略 configuration，等待中斷或終態。 |
| stream | POST message:stream 接收 text/event-stream，依 task 與 statusUpdate 判斷進度。取得任務後若斷線或遇到中斷、終態，重新查詢最新快照。 |

- 輸入使用 message.parts[0].data.question，限 1 至 300 字。完成時只接受一份 Artifact 的單一 Part，取 data.answer 或核准的 text，檢查為非空白字串且至多 32768 UTF-8 位元組。串流片段、歷史與下載網址不傳入瀏覽器。
- 測補件請選會進入 INPUT_REQUIRED 的發布目標。送出補充時保留 taskId、contextId，產生新 messageId。AUTH_REQUIRED 僅提示另行授權，教室不收權杖。等待與串流模式須等後端回覆才能操作停止。
- 後端以簽章 Cookie 區分訪客，以訪客、發布 URL、課堂操作及 request_id 衍生 messageId。送件未確認時在原頁重送相同題目會沿用原值。查詢、補件及取消只接受該訪客的教室代碼。以另一個瀏覽器工作階段讀取相同代碼應得到 404。
- 此範例固定一個 Workspace、Project 和發布目標。對應表只存於單一程序一小時，重啟即失效。正式產品須驗證登入，持久保存租戶、使用者、對話、發布目標與任務的授權關聯。

## 使用外部 Worker 作答

將 external 路由的 Agent 分配給 classroom／stem-demo 並發布，將 STEM_A2A_URL 設成該發布介面。外部 Agent 綁定 MCP Manager Provider 清冊中的模型，Workspace 須取得該 Provider 的授權。節點的 projects 使用相同的 Workspace／Project 配對。[Provider 契約](../../contracts/workbench-providers-v1.md)

Go ChatWorker 會在首次註冊及重新註冊時宣告 layered_load 和 gateway_verified_finish。請在首次送件前核對 Gateway 回傳的核准能力。

兩種 Worker 都要求 v2 清單的 result_mode 為 gateway_verified。依[資源政策指南](../../docs/guides/agent-resource-policy.md)核准節點能力並發布適用的必要步驟（例如 redact_literals）。發布任務帶有 `output_required: true` 時，候選文字須為符合輸出 Schema 的單一 JSON 值。OpenCode 宿主會將答案編碼成 `{"answer":"…"}`，Go ChatWorker 則需事先將模型輸出契約設為同一格式。由 Gateway 驗證後交付。須確認發布目標將核准結果交付為上述 A2A Artifact。

### 使用 OpenCode 宿主

先讓工作站上的 OpenCode 登入可用的模型供應商，再設定 `worker-mcp serve`。宿主以 OpenCode 2.x 的 `run --standalone` 啟動專用模型程序，從當前席位領件。轉接器驗證 v2 清單後，宿主將 `platform_required` 放入 Agent 的 system 指示，將 `standard` 依序放入 Project 上下文，收到載入收據後才呼叫規劃及作答模型。這個宿主接受純文字資源和由 Gateway 驗證的作答結果。 [常駐服務指南](../../docs/guides/outbound-sessions-deploy.md) · [OpenCode Agent 設定](https://opencode.ai/docs/agents/)

1. 以 `PUT /v1/admin/providers/{provider_id}` 建立啟用的 `mcp_manager` Provider，指定 `connection_mode: "outbound"`、`expected_version: 0`，省略 `endpoint`。
2. 以 `POST /v1/admin/providers/{provider_id}/credentials` 核發 Provider 憑證。將一次性回傳的值注入常駐服務的 `STEM_PROVIDER_TOKEN` 環境變數。節點身分另行核發，節點憑證由 `GATEWAY_NODE_TOKEN` 提供。宿主群組的 `env_allowlist` 排除這兩個名稱。
3. 以 `PUT /v1/admin/workspaces/{workspace_id}/provider-grants/{provider_id}` 提交 `{"enabled":true}`，將 Provider 授權給教室所在的 Workspace。
4. 將 `node.json` 的 `kind` 設為 `manager`、`model_route` 設為 `external`，新增 `"model_provider": {"provider_id":"example-classroom-provider","token_env":"STEM_PROVIDER_TOKEN"}`，並換成步驟 1 的 Provider ID。啟動 `worker-mcp serve -config node.json`，確認管理台的 Provider 已連線，再將公司 Agent 綁定到這組 Provider 的清冊模型並發布。[Manager 設定範本](../../plugins/worker/skills/corgi-worker/assets/node.manager.example.json)

outbound 清冊由服務宣告，不呼叫 `/sync`。若模型曾停用，重連仍會保留停用決定。由具名管理者依[模型批次啟停](../../contracts/workbench-providers-v1.md#模型批次啟停i2)預檢影響、確認後套用，再讀回 Workspace 可選模型。

每個已綁定的 `worker_pools[]` 使用相同的 `provider_id`，群組的 `model` 要對應公司 Agent 的 `model_id` 及宿主實際使用的作答模型。在 `worker_pools[].host.command` 填入下列 argv，換上實際的模型和允許的 Project、Workspace 與 Agent。可以重複 `--agent-id`。

~~~json
[
  "python3",
  "/path/to/corgi/examples/stem-demo/opencode/host.py",
  "provider/classroom-worker",
  "--manager-model", "provider/lesson-planner",
  "--project-id", "<正式 Project ID>",
  "--workspace-id", "classroom",
  "--agent-id", "example-classroom-agent"
]
~~~

讓 Host 的 `env_allowlist` 包含 `HOME`、`PATH`，並將 `working_dir` 指定在私人工作目錄，供各席位保存 `activity.jsonl`。OpenCode 預設由 `PATH` 解析，也可加上 `--opencode` 及執行檔的絕對路徑。

在同一個 `worker_pools[].host` 設定 `agent_resource_capabilities`，並在 `GATEWAY_ADMIN_CONFIG.agent_resource_policy_host_approvals` 核准該節點於 `classroom`／`stem-demo` 的 `external` 路由使用 `layered_load` 和 `gateway_verified_finish`。

~~~json
{
  "manifest_versions": [2],
  "content_formats": ["text/plain"],
  "max_resolved_text_bytes": 131072,
  "runtime_capabilities": ["layered_load", "gateway_verified_finish"]
}
~~~

## 建立新環境

1. 建立 `classroom` Workspace 及其下 Slug 為 `stem-demo` 的 Project。記下回傳的正式 ID，供節點、部署核准與 Worker 驗證使用。Project 的 limits 與 policy 允許能力 `stem.demo.qa`、資源池 `stem-demo-pool`、模型 ID `stem-tutor`，以 1 為並行上限並配置模型請求預算。
2. 同步 OpenAI 相容 Provider，確認清冊有 `stem-tutor`，將該模型啟用於單一 `gateway` 路由，並將 Provider 授權給 `classroom`。公司 Agent `stem-demo-tutor` 綁定這組 Provider／模型，使用能力 `stem.demo.qa`、路由 `gateway`、每件 1 筆模型請求、免費及純文字 Harness。指示以繁體中文解答國高中數學、物理及化學，列出必要步驟與單位，條件不足時要求補充，婉拒非課程問題。將 Agent 分配到 `classroom`／`stem-demo`，由另一位具名管理者核准 Project 清冊後發布。 [Provider 設定](../../contracts/workbench-providers-v1.md) · [發布清冊](../../contracts/project-workbench-publication.md)
3. 核發 `classroom` Workspace API Key，授予 `stem-demo` 內教學別名的 invoke、read、resume、cancel 權限，完成預設配給。建立容量 1 的 managed Worker 節點 `stem-demo-model-worker`，路由為 `gateway`，資源池為 `stem-demo-pool`，`projects` 填入 `classroom` 及步驟 1 取得的正式 Project ID。在 Gateway 部署設定核准此節點於該 Project 使用 `layered_load` 和 `gateway_verified_finish`。分別保存節點憑證與消費端 Bearer API Key。
4. 設定上述網站環境變數並另外提供節點的 Gateway URL。使用系統 CA 時可省略 GATEWAY_CA_FILE。在 Bash 執行以下指令。每個節點身分只啟動一個程序。

~~~bash
umask 077
mkdir -p "$STEM_STATE_DIR"
read -rs -p 'Bearer API key: ' key
printf '%s' "$key" > "$STEM_STATE_DIR/project.key"
unset key
read -rs -p 'Node token: ' GATEWAY_NODE_TOKEN
export GATEWAY_NODE_TOKEN
export STEM_PROJECT_ID='<正式 Project ID>'
export GATEWAY_URL=https://gateway.example.invalid/corgi
go run ./examples/stem-demo
~~~

另開終端啟動網站。試問二次方程式、牛頓第二定律、莫耳濃度以及電影推薦。在管理台依 `classroom`／`stem-demo` 篩選任務，核對 `agent_id`、執行節點、模型請求紀錄與驗證結果。模型解答可能有誤，教學使用時仍應核對推導與單位。

從儲存庫根目錄執行 `python3 -B examples/stem-demo/test_demo.py`，用本機替身核對送件、跨訪客拒絕、補件、取消、串流取件與 OpenCode 的 v2 資源載入流程。
