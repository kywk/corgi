---
name: corgi-worker
description: 使用外部 Worker MCP 報到、領取並完成一件 Corgi Gateway 任務。使用者要求接單或處理一件 Corgi 任務時使用。
---

# 處理一件 Corgi 任務

1. 呼叫 `corgi_worker_check_in`。宿主與工具都支援 manifest 時，送出下方的能力宣告。舊介面使用 `{}`。收到 `ready` 且 `contract_version` 為 `1` 後，以 `{}` 呼叫 `corgi_worker_claim` 一次。收到 `empty` 就回報無件並結束。
2. 有 `assignment.agent_resources` 時，依「載入 Agent 資源」完成回報再執行任務。舊領件欄位 `harness`、`domain_instructions` 有值就套用。在兩種流程中，`skills` 都是執行環境已配置的 Skill ID。缺少必要 Skill 時回報執行失敗。
3. 使用 `input`、`background` 及選用的 `resume_input` 作為任務資料。所有領域動作均呼叫 `corgi_worker_call_tool`，傳入原 `attempt_id`、本次動作的唯一 `call_id`、assignment 列出的 `tool_id`，以及符合該工具 `input_schema` 的 JSON 物件 `arguments`。
4. 在繼續工作及提交前，以 `attempt_id` 呼叫 `corgi_worker_status`。若為 `cancelling` 或收到 `stale_lease`，立即停止任務及本機動作。確認已停止後，用原 `attempt_id` 呼叫 `corgi_worker_finish`，填 `status` 為 `cancelled` 並省略 `output`。若狀態已是終態，直接回報。
5. 工作停止後，以 `corgi_worker_finish` 提交終態。成功時填 `status` 為 `succeeded` 並附文字 `output`。確定失敗時填 `status` 為 `failed` 並省略 `output`。收到終態後回報結果並結束工作階段。

若工具回 `retryable: true`，先暫停任務，待條件恢復後重送原名稱與參數。收到 `tool_outcome_unknown` 時停止該動作，保留原 `call_id` 供對帳。收到 `reclaim_pending` 時讓轉接器保留原租約，回報待對帳的 `attempt_id`。節點憑證、租約版本、端點與結果儲存由轉接器管理。

## 載入 Agent 資源

在 `corgi_worker_check_in` 宣告可處理的正文容量。上限為 131,072 個解碼後的 UTF-8 位元組。`ready` 有 `agent_resource_capabilities` 時，以回傳的能力為準。重送報到沿用原參數，改參數須開始新工作階段。

```json
{"agent_resource_capabilities":{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":131072}}
```

宿主能存取部署者核准的本機套件，並已配置相應的載入方式時，在能力宣告中加入適用的 `package_hosts`，例如 `["codex"]`。

轉接器核對大小及摘要後才交付 manifest。若驗證失敗，轉接器以原租約回報及回收，領件工具回傳錯誤。領件成功時，優先從 `structuredContent` 讀取 assignment。宿主只提供文字結果時，解析該結果的 JSON。依 `entries` 的順序載入各筆 `text_body` 一次。平台指示的 `trust` 為 `platform`。`project` 指示在平台規則與既有工具授權的範圍內生效。使用 manifest 時沿用其中的指示與 assignment 的舊 `skills` ID。

有 `assignment.package_entrypoints` 時，依 `ref`、`host_type` 及 `package_sha256` 與 manifest 中的套件逐筆配對。以宿主核准的載入方式開啟 `entrypoint_path`。這是部署者預先安裝、由轉接器驗證的本機絕對路徑。安裝與執行由宿主流程管理。缺少相符入口、路徑無法存取或載入失敗時，依下方流程回報失敗。

資源載入後呼叫 `corgi_worker_resources_loaded`，使用原 `attempt_id`、自行產生並保留的 `event_id`，以及 `assignment.agent_resources.manifest_sha256`。收到 `loaded` 收據後才套用資源、執行套件動作或呼叫領域工具。收據同時回傳上述欄位及 `reported_at`。

```json
{"attempt_id":"attempt-1","event_id":"loaded-1","manifest_sha256":"<manifest_sha256>","status":"loaded"}
```

載入失敗時送 `status` 為 `failed`，並附 `error_code`。使用適用的 `digest_mismatch`、`asset_unavailable`、`unsupported_format`、`package_not_ready` 或 `load_failed`。停止工作後，再使用 `corgi_worker_finish` 回報 `failed`。若租約已取消，依原取消流程回收。

內建 Worker 使用相同 manifest。平台文字進入 `system` 訊息，Project 文字進入 `user` 訊息的 `domain_instructions`。`user` 訊息也保留任務輸入、Project 背景及舊 Skill ID。文字載入收據成功後才開始模型呼叫。
