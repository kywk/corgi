# 國高中數學與理化教室

學生網站把問題交給同源 Python 後端。後端持有 `classroom` Workspace 下 `stem-demo` Project 的 Key，用同一訪客身分從 `GET /v1/targets` 探索教室 Agent，再向 `POST /v1/tasks` 提交型別為 `agent` 的目標。Worker 依 v2 資源清單取得教學指示，透過 Gateway 呼叫受管模型並保存答案。瀏覽器透過後端查詢任務狀態與答案。

## 在本機啟動教室

建議使用仍受支援的 Python 3.13（與 Compose 映像一致）。在已有教室憑證及結果資料夾的工作站，確認教室 Worker 在線後，從 repo 根目錄啟動網站：

~~~sh
export GATEWAY_URL=https://gateway.example.invalid/corgi
export GATEWAY_CA_FILE=/path/to/trusted-ca.pem
export STEM_STATE_DIR="$HOME/.local/share/corgi-stem-demo"
python3 examples/stem-demo/site/server.py
~~~

開啟 http://127.0.0.1:8787 。後端讀取 STEM_STATE_DIR/project.key 與 results 子目錄。網站重啟後會產生新的訪客 Cookie 簽章金鑰。模型推論需要 Gateway 可連到已設定的 Provider。

## 使用外部 Worker 作答

這一節示範使用 Project Key 將 `external` 路由的任務派給外部宿主。受管模型的接線見「建立新環境」。

將使用 `external` 路由的 Agent 分配給 `classroom`／`stem-demo`，並發布到該 Project 的清冊。設定教室服務的 `STEM_AGENT_ID` 為該 Agent ID，預設值為 `stem-demo-tutor`。外部 Agent 綁定 MCP Manager Provider 清冊中的模型，Workspace 須取得該 Provider 的授權。節點的 `projects` 使用相同的 Workspace／Project 配對。 [Provider 契約](../../contracts/workbench-providers-v1.md)

將 Worker 的 `result_url` 指向教室的 `/worker-results`，並在 `STEM_STATE_DIR/result.key` 與 Worker 回呼設定使用同一組權杖。回呼的 `output` 使用字串，教室保存答案並傳回 `result_ref`。原訪客可於任務成功後讀回答案。

### 使用 OpenCode 宿主

先讓工作站上的 OpenCode 登入可用的模型供應商，再設定 `worker-mcp serve`。宿主以 OpenCode 2.x 的 `run --standalone` 啟動專用模型程序，從當前席位領件。轉接器驗證 v2 清單後，宿主將 `platform_required` 放入 Agent 的 system 指示，將 `standard` 依序放入 Project 上下文，收到載入收據後才呼叫規劃及作答模型。這個宿主接受純文字資源和宿主保存的作答結果。 [常駐服務指南](../../docs/guides/outbound-sessions-deploy.md) · [OpenCode Agent 設定](https://opencode.ai/docs/agents/)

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
  "--project-id", "stem-demo",
  "--workspace-id", "classroom",
  "--agent-id", "example-classroom-agent"
]
~~~

讓 Host 的 `env_allowlist` 包含 `HOME`、`PATH`，並將 `working_dir` 指定在私人工作目錄，供各席位保存 `activity.jsonl`。OpenCode 預設由 `PATH` 解析，也可加上 `--opencode` 及執行檔的絕對路徑。

在同一個 `worker_pools[].host` 設定 `agent_resource_capabilities`，並在 `GATEWAY_ADMIN_CONFIG.agent_resource_policy_host_approvals` 核准該節點於 `classroom`／`stem-demo` 的 `external` 路由使用 `layered_load`。

~~~json
{
  "manifest_versions": [2],
  "content_formats": ["text/plain"],
  "max_resolved_text_bytes": 131072,
  "runtime_capabilities": ["layered_load"]
}
~~~

## 建立新環境

1. 建立 `classroom` Workspace 及其下的 `stem-demo` Project。Project 的 limits 與 policy 允許能力 `stem.demo.qa`、資源池 `stem-demo-pool`、模型 ID `stem-tutor`，以 1 為並行上限並配置模型請求預算。
2. 同步 OpenAI 相容 Provider，確認清冊有 `stem-tutor`，將該模型啟用於單一 `gateway` 路由，並將 Provider 授權給 `classroom`。公司 Agent `stem-demo-tutor` 綁定這組 Provider／模型，使用能力 `stem.demo.qa`、路由 `gateway`、每件 1 筆模型請求、免費及純文字 Harness。指示以繁體中文解答國高中數學、物理及化學，列出必要步驟與單位，條件不足時要求補充，婉拒非課程問題。將 Agent 分配到 `classroom`／`stem-demo`，由另一位具名管理者核准 Project 清冊後發布。 [Provider 設定](../../contracts/workbench-providers-v1.md) · [發布清冊](../../contracts/project-workbench-publication.md)
3. 核發 `stem-demo` 的 Project Key。建立容量 1 的 managed Worker 節點 `stem-demo-model-worker`，路由為 `gateway`，資源池為 `stem-demo-pool`，`projects` 指向 `classroom`／`stem-demo`。在 Gateway 部署設定核准此節點於該 Project 使用 `layered_load`。分別保存節點憑證與 Project Key。
4. 設定上述 Gateway 與資料夾環境變數；使用系統 CA 時可省略 GATEWAY_CA_FILE。在 Bash 執行以下指令。每個節點身分只啟動一個程序。

~~~bash
umask 077
mkdir -p "$STEM_STATE_DIR/results"
read -rs -p 'Project key: ' key
printf '%s' "$key" > "$STEM_STATE_DIR/project.key"
unset key
read -rs -p 'Node token: ' GATEWAY_NODE_TOKEN
export GATEWAY_NODE_TOKEN
export STEM_RESULTS_DIR="$STEM_STATE_DIR/results"
go run ./examples/stem-demo
~~~

另開終端啟動網站。試問二次方程式、牛頓第二定律、莫耳濃度以及電影推薦。在管理台依 `classroom`／`stem-demo` 篩選任務，核對 `agent_id`、執行節點、模型請求紀錄與結果參照。模型解答可能有誤，教學使用時仍應核對推導與單位。

從儲存庫根目錄執行 `python3 -B examples/stem-demo/test_demo.py`，用本機替身核對探索、送件與 OpenCode 的 v2 資源載入流程。
