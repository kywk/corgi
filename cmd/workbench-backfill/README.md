# PW02 範圍回填

在隔離 PostgreSQL 複本上，將已確認的歸屬放入 manifest。以下是凍結 fixture 中的一筆合成對照。

```json
{
  "mappings": [
    {
      "legacy_scope": {"project_id": "pw01-alpha", "workspace_id": "qa"},
      "scope": {"workspace_id": "team-alpha", "project_id": "alpha-qa"},
      "source": "synthetic/pw01-scope",
      "confirmed_by": "fixture-owner"
    }
  ]
}
```

設定隔離複本的 `GATEWAY_DATABASE_URL` 後執行以下指令。命令套用 Gateway migration，再於同一筆交易中寫入確認對照並產生勾稽報表。`-as-of` 固定 Key 到期時間的比較基準，其餘資料讀取交易中的現況。使用空的 `mappings` 陣列可讀取目前的對照與勾稽結果。

```sh
go run ./cmd/workbench-backfill -manifest ownership.json -as-of 2026-12-03T06:00:00Z > pw02-report.json
GATEWAY_TEST_DATABASE_URL="$GATEWAY_DATABASE_URL" go test ./internal/gateway -run '^TestPostgresPW02ScopeBackfill$' -count=1 -v
```

`before` 依舊複合範圍計數，`projected` 與 `retained` 的加總應等於來源。`key_grants` 按有效期內且未撤銷的消費 Key 白名單逐項計數。一把舊 Key 涵蓋未確認範圍時，整把留在 v1。`key_grants` 清單提供替代 Key 的來源 ID 與單一新 Project。相容查詢另即時檢查原 Key 狀態、Workspace 政策與原使用者。

金額沿用原帳本，按幣別、原帳期及單位列示。成功任務費按 UTC 入帳月份彙總。缺價維持 `null`。只有舊 Project 或全域範圍的資料留在原權限範圍。`exceptions` 列出未認領、孤兒、候選衝突及保留在 v1 的 Key。完成命令表示對照已提交及報表已產出，切換須逐範圍核對例外、計數、餘額及授權。

Gateway 內部呼叫端可使用 `WorkbenchScopeForLegacy` 與 `LegacyScopeForWorkbench` 查雙向對照。`WorkbenchAgents` 和 `WorkbenchTask` 接受受信任的驗證層提供的 `WorkbenchConsumerIdentity`，其新範圍由已驗證的替代憑證固定。歷史任務、attempt、模型收據及稽核皆沿用原資料列。
