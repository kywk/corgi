# 國高中數學與理化教室

學生網站把問題交給同源 Python 後端。後端以 Project key、訪客身分、教室 Workspace 和設定的 Agent ID 呼叫 Gateway。Corgi 負責授權與派工，Worker 作答並保存結果。瀏覽器透過後端查詢任務狀態與答案。公司 Agent 的 Harness 決定教學範圍，模型由 Worker 的執行環境配置。

## 在本機啟動教室

建議使用仍受支援的 Python 3.13（與 Compose 映像一致）。在已有教室憑證及結果資料夾的工作站，確認教室 Worker 在線後，從 repo 根目錄啟動網站：

~~~sh
export GATEWAY_URL=https://gateway.example.invalid/corgi
export GATEWAY_CA_FILE=/path/to/trusted-ca.pem
export STEM_STATE_DIR="$HOME/.local/share/corgi-stem-demo"
python3 examples/stem-demo/site/server.py
~~~

開啟 http://127.0.0.1:8787 。後端讀取 STEM_STATE_DIR/project.key 與 results 子目錄。網站重啟後會產生新的訪客 Cookie 簽章金鑰。模型推論需要工作站可連到供應商；Gateway 可以部署於內網。

## 使用外部 Worker 作答

將外部 Agent 分配給 `stem-demo/classroom`，並設定教室服務的 `STEM_AGENT_ID` 為該 Agent ID。預設值為 `stem-demo-tutor`。

將 Worker 的 `result_url` 指向教室的 `/worker-results`，並在 `STEM_STATE_DIR/result.key` 與 Worker 回呼設定使用同一組權杖。回呼的 `output` 使用字串，教室保存答案並傳回 `result_ref`。原訪客可於任務成功後讀回答案。

### 使用 OpenCode 宿主

先讓工作站上的 OpenCode 登入可用的模型供應商，再依 [常駐服務指南](../../docs/guides/outbound-sessions-deploy.md) 設定 `worker-mcp serve`。宿主以 OpenCode 2.x 的 `run --standalone` 啟動專用模型程序，從當前席位領件，先用規劃模型整理教學步驟，再用該席位的模型作答。將外部 Agent 設為純文字作答，工具及 Agent 資源由其他支援的宿主處理。

在每個 `worker_pools[].host.command` 填入下列 argv，換上實際的模型與允許的 Project、Workspace 和 Agent。可以重複 `--agent-id`。每個池宣告的 `model` 與實際使用的作答模型要對應。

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

## 建立新環境

1. 平台建立 stem-demo Project 與 classroom Workspace。Project limits 和 policy 都允許 classroom、能力 stem.demo.qa、資源池 stem-demo-pool、模型 stem-tutor；併行上限 1，模型請求預算依部署者配置。
2. 建立並啟用 Project 模型 stem-tutor，只開 node_direct 路由。建立公司 Agent stem-demo-tutor，能力 stem.demo.qa、路由 node_direct、模型 stem-tutor、每件模型請求額度 1、免費、無工具。將 Agent 分配給 classroom。Harness 指示它以繁體中文解答國高中數學、物理、化學，列出必要步驟和單位，條件不足時要求補充，婉拒非課程問題與危險操作。
3. 核發 classroom 專用 Project key；建立 managed Worker 節點 stem-demo-model-worker，容量 1、相同 Project 及資源池、路由 node_direct。分別保存 node token 與 Project key。
4. 設定上述 Gateway 與資料夾環境變數；使用系統 CA 時可省略 GATEWAY_CA_FILE。在 Bash 執行以下指令。每個節點身分只啟動一個程序。

~~~bash
umask 077
mkdir -p "$STEM_STATE_DIR/results"
read -rs -p 'Project key: ' key
printf '%s' "$key" > "$STEM_STATE_DIR/project.key"
unset key
read -rs -p 'Node token: ' GATEWAY_NODE_TOKEN
read -rs -p 'Provider key: ' STEM_PROVIDER_TOKEN
export GATEWAY_NODE_TOKEN STEM_PROVIDER_TOKEN
export STEM_MODEL_ENDPOINT=https://your-provider.example/v1/chat/completions
export STEM_PROVIDER_MODEL=your-provider-model
export STEM_RESULTS_DIR="$STEM_STATE_DIR/results"
go run ./examples/stem-demo
~~~

另開終端啟動網站。試問二次方程式、牛頓第二定律、莫耳濃度以及電影推薦。在管理台依 stem-demo 篩選任務；核對 agent_id、執行節點、模型請求紀錄與結果參照。模型解答可能有誤，教學使用時仍應核對推導與單位。
