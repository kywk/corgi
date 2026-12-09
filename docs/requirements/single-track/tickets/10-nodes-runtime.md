# 10: 節點與 runtime 單軌

**對應需求：** ST-08

**What to build:** 節點只透過 session 連線，資源清單只接受 v2。保留 WebSocket 不可用時的長輪詢與外部 MCP 協定版本協商。

**Blocked by:** [02](02-flyway-baseline.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 3、10 項。

**Status:** in-progress（`cmd/worker-mcp` 的 HTTP 心跳確認路徑待決；節點 HTTP 層測試待 05–08 的共用 fixture 改寫，見 pm-report）

- [x] 刪除 `POST /v1/nodes/{id}/heartbeat` 與 `runtime` 中 session 失敗退回舊協定的路徑，連同 `TestSessionNotFoundFallsBackToLegacyProtocol`、`TestSessionReopenNotFoundFallsBackAfterRollback`、`TestSessionDisabledUsesLegacyProtocol`。
- [x] `node_readiness.go` 只接受 v2 清單；回報 v1 時拒絕註冊並給出明確錯誤碼。
- [ ] `cmd/node`（已完成）、`cmd/worker-mcp`（未完成）、`integration/outbound-sessions/osctl`（已完成）去除舊協定與 session 關閉選項。
- [x] `contracts/node-sessions-v1.md` 改為自成一體，不引用 HTTP 心跳。
- [x] `nodes.go` 中與模型相關的舊判斷交由 07；兩者同檔衝突時後合併者解衝突。
- [x] 基線 schema 的「節點」分區定稿。
