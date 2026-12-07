---
name: corgi-worker
description: Worker 模式：以外部 Worker MCP 常駐接單（或單件模式），報到、領取並完成一件 Corgi Gateway 任務；宿主在 Manager 模式下也用本 Skill 處理單件任務。使用者要求接單或處理一件 Corgi 任務時使用。要設定多名額的工頭用 corgi-manager-mode，推論供應服務用 corgi-manager。
---

# 處理一件 Corgi 任務

## 常駐模式（預設）

預設由常駐服務 `worker-mcp serve` 持有節點連線並領件，領到任務後才啟動宿主，宿主以 `worker-mcp attach` 連到該任務專屬的本機 socket。Skill 的流程不變（check_in → claim → 工具 → finish），宿主不持有任何憑證。舊的單件模式（宿主自己啟動 `worker-mcp -config`）仍保留，供除錯與相容。

**安裝前必須取得使用者明確同意。** 先向使用者說明下列內容，使用者同意後才建立設定、載入 launchd／systemd：

- 運作方式：常駐服務開機後持續連 Gateway，空閒時只送心跳與等待通知；有任務才啟動一個宿主處理，處理完立即結束宿主。
- 資源占用：空閒時為一個小型 Go 程序（記憶體數十 MB 以下、近乎無 CPU）。執行任務時多一個宿主程序，其資源由宿主與模型決定；`max_runtime_seconds` 限制單件時間。
- 權限：服務以安裝者身分執行，持有節點 token（`node.env`，權限 0600）。宿主只繼承 `env_allowlist` 列出的環境變數，拿不到節點 token 或 callback 憑證；宿主能做的本機動作取決於宿主自己的權限設定，請限制其工具與目錄。
- 停止方式：macOS `launchctl bootout gui/$(id -u)/com.corgi.worker`；Linux `systemctl --user disable --now corgi-worker`。停止時進行中的任務會被取消回收，再次啟動會對帳舊租約，不會重做舊工作。

launchd／systemd 範本在 `plugins/worker/templates/`，設定範例為 `assets/node.serve.example.json`。常駐模式下 `corgi_worker_check_in` 可不帶參數；若帶 `agent_resource_capabilities`，須涵蓋設定檔 `host.agent_resource_capabilities` 所宣告的能力，否則回 `invalid_state`。`corgi_worker_claim` 回常駐服務已領到的任務；收到 `empty` 以外的結果才會有宿主，宿主不需要自行輪詢。

## 單件模式

首次設定以本 Skill 目錄為基準。macOS／Linux 需有 Go 1.23 以上、sh 與 tar。複製 `assets/node.example.json` 到部署目錄，依已核發的 external 節點填 Gateway、節點 ID、Project、工具、回呼端點及獨立可寫的 state_dir。由部署者注入 GATEWAY_NODE_TOKEN 和設定檔 token_env 指定的密鑰。單獨安裝 Skill 時，在宿主的 stdio MCP 設定使用 `/bin/sh`，參數依序為本 Skill 的 `scripts/worker.sh` 絕對路徑、`-config`、節點 JSON 絕對路徑。以外掛安裝時設定 CORGI_WORKER_CONFIG 為節點 JSON 絕對路徑即可。啟動器從隨附原始碼離線建置轉接器。

1. 呼叫 `corgi_worker_check_in`。依「載入 Agent 資源」送出宿主支援的能力。收到 `ready` 且 `contract_version` 為 `1` 後，以 `{}` 呼叫 `corgi_worker_claim` 一次。收到 `empty` 就回報無件並結束。
2. 有 `assignment.agent_resources` 時，依「載入 Agent 資源」完成回報再執行任務。依本次 assignment 使用已配置的資源。缺少必要 Skill 時回報執行失敗。
3. 使用 `input`、`background` 及選用的 `resume_input` 作為任務資料。所有領域動作均呼叫 `corgi_worker_call_tool`，傳入原 `attempt_id`、本次動作的唯一 `call_id`、assignment 列出的 `tool_id`，以及符合該工具 `input_schema` 的 JSON 物件 `arguments`。
4. 在繼續工作及提交前，以 `attempt_id` 呼叫 `corgi_worker_status`。若為 `cancelling` 或收到 `stale_lease`、`resource_policy_emergency_disabled`，立即停止任務及本機動作。確認已停止後，用原 `attempt_id` 呼叫 `corgi_worker_finish`，填 `status` 為 `cancelled` 並省略 `output`。若狀態已是終態，回報終態。
5. 工作停止後，以 `corgi_worker_finish` 提交終態。成功時填 `status` 為 `succeeded` 並附文字 `output`。`result_mode` 為 `gateway_verified` 時，把候選正文交給此工具即可，由 Gateway 驗證必要步驟並發布結果。收到 `resource_policy_step_failed` 或 `resource_policy_result_mismatch` 時，先確認租約狀態。仍在 `running` 才回報 `failed` 並省略 `output`。收到終態後只回報狀態，讓原任務使用者至 Gateway 讀取發布結果。

若工具回 `retryable: true`，先暫停任務，待條件恢復後重送原名稱與參數。收到 `tool_outcome_unknown` 時停止該動作，保留原 `call_id` 供對帳。收到 `reclaim_pending` 時讓轉接器保留原租約，回報待對帳的 `attempt_id`。節點憑證、租約版本、端點與結果儲存由轉接器管理。

## 載入 Agent 資源

在 `corgi_worker_check_in` 宣告可處理的正文容量。上限為 131,072 個解碼後的 UTF-8 位元組。`ready` 有 `agent_resource_capabilities` 時，以回傳的能力為準。重送報到沿用原參數，改參數須開始新工作階段。

```json
{"agent_resource_capabilities":{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":131072}}
```

宿主能存取部署者核准的本機套件，並已配置相應的載入方式時，在能力宣告中加入適用的 `package_hosts`，例如 `["codex"]`。

只有部署者已設定宿主的分層載入方式時，才宣告 v2。宿主能以 `corgi_worker_finish` 送交候選結果時，可以一併宣告 `gateway_verified_finish`。

```json
{"agent_resource_capabilities":{"manifest_versions":[1,2],"content_formats":["text/plain"],"max_resolved_text_bytes":131072,"runtime_capabilities":["layered_load","gateway_verified_finish"]}}
```

轉接器核對大小及摘要後才交付 manifest。領件成功時，優先從 `structuredContent` 讀取 assignment。宿主只提供文字結果時，解析該結果的 JSON。依 `manifest_version` 載入各筆 `text_body` 一次。

- v1 依 `entries` 順序與每筆 `trust` 載入平台及 Project 指示。
- v2 依 `instruction_layers` 和各層的 `entries` 順序載入。把 `platform_required` 及其來源放入宿主的獨立優先指令區，把整個 `standard` 層放入較低權限的 Project context。若宿主無法依序安裝兩層，回報 `load_failed`。

任務輸入、`background` 及舊 `skills` ID 都留在任務上下文。執行時依 assignment 提供的工具清單及已核准的宿主綁定。

有 `assignment.package_entrypoints` 時，依 `ref`、`host_type` 及 `package_sha256` 與 manifest 中的套件逐筆配對。以宿主核准的載入方式開啟 `entrypoint_path`。這是部署者預先安裝、由轉接器驗證的本機絕對路徑。安裝與執行由宿主流程管理。缺少相符入口、路徑無法存取或載入失敗時，依下方流程回報失敗。

資源載入後呼叫 `corgi_worker_resources_loaded`，使用原 `attempt_id`、自行產生並保留的 `event_id`，以及 `assignment.agent_resources.manifest_sha256`。v2 另附同一 manifest 的 `policy_snapshot_digest`。等收到 `loaded` 收據再執行任務及呼叫領域工具。收據同時回傳上述欄位及 `reported_at`。

```json
{"attempt_id":"attempt-1","event_id":"loaded-1","manifest_sha256":"<manifest_sha256>","status":"loaded"}
```

載入失敗時送 `status` 為 `failed`，並附 `error_code`。使用適用的 `digest_mismatch`、`asset_unavailable`、`unsupported_format`、`package_not_ready` 或 `load_failed`。停止工作後，再使用 `corgi_worker_finish` 回報 `failed`。若租約已取消，依原取消流程回收。
