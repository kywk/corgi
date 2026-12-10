# 03: 外部 Manager 兼任 outbound 推論供應 session

**對應需求：** `external` 路由的公司 Agent 必須綁定在線的 `mcp_manager` Provider（[Provider 契約](../../../../contracts/workbench-providers-v1.md)、[節點 session v1 推論供應反向呼叫](../../../../contracts/node-sessions-v1.md#推論供應反向呼叫)）；lab 環境重建後教室 OpenCode Manager 無法重新上線。

**What to build:** 外部 Manager（`kind: "manager"`、`model_route: "external"`）的 Worker 群組以 `provider_id`、`model` 宣告模型。Gateway 只在 Provider 在線時派出 `external` 任務，判斷依據是 `gateway_provider_availability.available_until` 仍有效。如果 Provider 不在線，`tasks.go` 的政策檢查會把執行中的任務改成 `policy_revoked`。

`outbound` 模式的 Provider 必須由推論供應服務主動開 session（`/v1/model-providers/{provider_id}/sessions`），並持續送心跳。repo 目前沒有任何程式會開這個 session，`worker-mcp serve` 的 Manager 模式也不會。結果是外部 Manager 即使有心跳、群組也宣告了模型，任務仍然派不出去。

修改後，`worker-mcp serve` 在設定 `model_provider` 時，除了節點 session，還要用獨立的 Provider 身分維持一條 outbound Provider session。清冊來自綁定這個 Provider 的 Worker 群組。

**Blocked by:** 無

**Status:** done（合併回 `develop`）

## 決策

- **設定：** `node.json` 新增選用物件 `model_provider`，欄位為 `{"provider_id","token_env"}`。
  - 只允許 `kind: "manager"` 加 `model_route: "external"`，其他組合在載入設定時拒絕。
  - Provider 憑證只從 `token_env` 指定的環境變數讀取，不寫入設定、日誌或程序參數，也不得出現在任何群組的 `env_allowlist`。
  - 節點 token 與 Provider token 分開核發，互不共用。
- **清冊：**
  - `manager_id` 等於 `provider_id`。
  - `models` 是 `worker_pools[]` 中 `provider_id` 等於該 Provider 的群組 `model`，去重後排序。
  - `max_workers` 是這些群組的 `capacity` 總和；`busy_workers` 與 `free_slots` 取 runtime 目前的占用數。
  - `revision` 為正整數，保存在 `state_dir`，清冊內容改變時才遞增；重啟後清冊不變就沿用原值。
  - 有群組綁定其他 Provider ID 時，在載入設定時拒絕：一個程序只維持一條 Provider session。
- **推論呼叫：** `external` 路由不經 Gateway 呼叫模型。Provider session 收到 `offers` 時，逐筆 `accept`，接著以 `error.code: "not_sent"` 回報，不聯絡任何上游。這段行為寫進契約。
- **連線生命週期：**
  - Provider session 與節點 session 各自連線、重試、退避，任一條斷線都不影響另一條。
  - 沿用節點 session 的傳輸機制：WebSocket 為主，長輪詢為備援，心跳間隔也相同，確保最後一次心跳 60 秒內續期。
  - `SIGTERM` 時兩條 session 都正常關閉。
  - Provider 憑證遭撤銷時（`401`／`4001`），寫錯誤日誌並停止重試 Provider session，節點 session 繼續運作。
- **不做相容處理：** 開發階段不保留舊行為，也不做相容開關。`inbound` Provider 的行為不變。

## 驗收條件

- [x] `cmd/worker-mcp` 設定測試：
  - `model_provider` 只接受外部 Manager。
  - `token_env` 缺值或出現在 `env_allowlist` 時拒絕。
  - 群組綁定其他 Provider 時拒絕。
  - 清冊、`max_workers` 由群組推導，結果正確。
- [x] `runtime` 單元測試：
  - 開 session 時帶出正確清冊；`revision` 只在清冊改變時遞增，重啟後沿用。
  - 心跳帶 `busy_workers`、`free_slots`。
  - 收到 `offers` 會先 `accept`，再回 `not_sent`。
  - 憑證撤銷後停止重試，節點 session 不受影響。
  - WebSocket 被拒時改用長輪詢。
- [x] PostgreSQL 測例（Gateway 加真實 `worker-mcp serve` 程序，或等價的 runtime 整合測試）：
  - 外部 Manager 帶 `model_provider` 啟動後，Provider 的 `connection_state` 變成 `connected`。
  - 綁定該 Provider 與模型的 `external` 公司 Agent 收到任務後，由對應群組領件並完成。
  - 停掉 Provider session 超過 60 秒後，新任務不派出；恢復連線後可以派出。
- [x] 契約與文件：
  - `contracts/worker-mcp-v1.md`、`contracts/node-sessions-v1.md` 補述 `model_provider` 與 offer 的處理方式，並新增版本紀錄。
  - `docs/guides/outbound-sessions-deploy.md` 的 serve 參數表新增 `model_provider`。
  - `TestOpenAPIV1MatchesRoutes` 仍通過。
- [x] `examples/`：
  - `examples/stem-demo/README.md`「使用 OpenCode 宿主」補上建立 `outbound` Provider、核發 Provider 憑證、Workspace 授權與 `model_provider` 設定的步驟。
  - `plugins/worker/skills/corgi-worker/assets/` 補上 Manager 範例設定。
  - 執行對應的範例或契約測試。
- [x] `integration/`：檢查外部 Manager 相關案例，例如 `manager_pools_test.go`，更新斷言並執行。
- [x] `go build ./...`、`go vet ./...`、`go test -count=1 -p 1 ./cmd/... ./runtime/... ./internal/gateway/ ./integration/` 都通過。
- [x] `go test -count=1 -p 1 ./...` 全 repo 驗收通過（OpenCode 以 Go 1.27.5 跑 `-race` 全 repo 與 `integration/run.sh all` 通過，瀏覽器案例略過）。
- [x] 文件同步：交接文件記錄此限制已解決。

## 寫入範圍

- `cmd/worker-mcp/`：設定、serve 組裝及其測試。
- `runtime/`：新增 Provider session 用戶端，修改 `session_client.go`、`session_manager.go`，以及相關測試。
- `internal/gateway/`：只有在與契約不一致時才修改，修改前先在 `pm-report.md` 註明。
- `contracts/worker-mcp-v1.md`、`contracts/node-sessions-v1.md`、`docs/guides/outbound-sessions-deploy.md`。
- `examples/stem-demo/`、`plugins/worker/`、`integration/` 受影響的案例。
- `docs/handoff/single-track.md`。
