# 單軌重建驗收紀錄

記錄決策、各波整合結果、殘留檢查與完整驗收。區分通過、略過與尚待環境驗證。

## 決策紀錄

| 日期 | 決策 | 來源 |
| --- | --- | --- |
| 2026-12-09 | 開發階段不保留向下相容、舊資料保存或轉移；資料庫可全部清空重建。 | 使用者 |
| 2026-12-09 | 採 Workspace ⊃ Project 為唯一模型，移除 v1 複合範圍與 v1 角色（規格 D1）。 | 使用者 |
| 2026-12-09 | 路由改為乾淨資源路徑，刪除 `/workbench` 字首（D2）。 | 使用者 |
| 2026-12-09 | 實際導入 Flyway，只留 `V1__baseline.sql`；未來 schema 變更全部走 Flyway，寫入 AGENTS.md（D3、D4）。 | 使用者 |
| 2026-12-09 | 消費端治理 01–17 的功能保留並改掛新範圍，只刪過渡機制（D5）。 | 使用者 |
| 2026-12-09 | Key 只有消費端用途；價格掛在 Provider 模型；Project 設定不再跨 Workspace 共用（D6–D8）。 | PM 定案，可由使用者推翻 |

## 整合分支失敗清單

02 合併後建立；每波更新。格式：`套件／測試 → 負責 ticket → 狀態`。

| 波次 | 失敗數 | 備註 |
| --- | --- | --- |
| W1 | — | |

## 殘留檢查

16 執行，命中必須全部在允許清單內：

```sh
rg -n -i 'legacy|backfill|deprecat|scope_mappings|project_admin|platform_admin|/workbench/|legacy_visibility|token_format|x-corgi-planned' \
  --glob '!docs/requirements/single-track/**' --glob '!docs/requirements/consumer-governance/**' .
ls internal/gateway/migrations 2>/dev/null && echo "內建遷移仍存在"
ls db/migrations   # 只應有 V1__baseline.sql
```

| 允許命中 | 原因 |
| --- | --- |
| `runtime/mcp_http.go` 的 MCP 協定版本常數 | 外部 MCP 伺服器互通（規格 D9） |
| 已完成需求目錄中的歷史紀錄 | 歷史文件，不描述現行行為 |

## 驗收案例

| 編號 | 案例 | 對應需求 | 結果 |
| --- | --- | --- | --- |
| ST-A1 | 空資料庫 `scripts/flyway.sh migrate`、`validate` 成功；版本不符時 Gateway 拒絕啟動 | ST-10 | |
| ST-A2 | 只用 API：建 Workspace → 建 Project → 授權 Provider → 分配與發布 Agent → 發 Key → `/v1/tasks` 送件 → 查成本與稽核 | ST-01、ST-02、ST-04、ST-06 | |
| ST-A3 | 同 Workspace 兩個 Project、跨 Workspace 的 Key 與管理操作皆 404 | ST-02、ST-05 | |
| ST-A4 | OpenAPI `paths` 與註冊路由嚴格一致；舊字首不存在 | ST-03 | |
| ST-A5 | `/v1/tasks` 與 A2A 任務互相可見；跨 Project 404 | ST-04 | |
| ST-A6 | 消費端治理整合案例以新範圍通過（事件、雙實例流量、暫停、申請單、外洩） | ST-09 | |
| ST-A7 | 節點回報 v1 清單被拒；WebSocket 被拒時長輪詢可運作 | ST-07、ST-08 | |
| ST-A8 | 管理台建置、單元測試、smoke、390px、鍵盤 | ST-11 | |
| ST-A9 | `go test -race -p 1 ./...` 全部通過 | 全部 | |
| ST-A10 | 殘留檢查只剩允許命中 | ST-12 | |

## 批次結果

| 波次 | 合併提交 | 整合檢查 | 備註 |
| --- | --- | --- | --- |
