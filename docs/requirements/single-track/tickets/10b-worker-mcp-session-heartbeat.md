# 10b: worker-mcp 心跳改走 session

**對應需求：** ST-08

**What to build:** `cmd/worker-mcp` 的 bridge 不再呼叫 HTTP `/heartbeat`。需要同步確認時（`applyState`、`pulse`、`checkIn`），在既有 session 上送出帶 `seq` 的 `heartbeat` 訊息並等待 Gateway 回應相同 `seq` 的確認；不得為此另開 session。刪除無 session 時的計時 HTTP 心跳。

**Blocked by:** [10](10-nodes-runtime.md)

**Status:** todo

- [ ] bridge 的同步確認改走 session 心跳；逾時回錯誤並由現有重連流程處理。
- [ ] 刪除 `noSessions` 與 HTTP 心跳路徑及其設定。
- [ ] `cmd/worker-mcp` 設定與 `plugins/*` 的 node／manager 範例改為含 `workspace_id` 的 `projects` 形狀。
- [ ] `cmd/worker-mcp` 的 `TestLive*` 與 postgres 測試通過（需要 Project 的測試以 04 的 API 建立範圍）。
