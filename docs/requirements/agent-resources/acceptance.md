# Harness 與 Skill 管理驗收

各批實作由 Herdr Core 啟動 GPT‑6.2 Sol max。獨立工作樹依功能合併至 `feature/agent-resources`。以下紀錄採用合成資料及隔離 PostgreSQL；既有 18081 環境供使用者除錯。

| 批次 | Herdr 工作階段 | 驗收證據 |
| --- | --- | --- |
| B0 契約與基線 | `t17k`、`t17m` | 正式路徑與 OpenAPI 一致，舊版正文、Skill ID、繼承、零項、核准子集與 MCP 形狀通過。 |
| B1 資源庫 | `t17n`、`t17p` | PostgreSQL 核對範圍授權、版本比對、重送與具名覆核。Chrome 建立草稿、發布、查看版本及 390px Project 隔離通過。 |
| B2 版本引用 | `t17q`、`t17t` | Project 跨範圍引用遭拒。平台及 Project 順序與快照一致，發布 v2 後仍沿用原固定版本，重送取回同一任務。 |
| B3 執行節點與 MCP | `t17r`、`t17s`、`t17z` | 舊節點相容與派工篩選、內建 Worker 載入、租約回執及診斷投影通過。外部 Codex 再以獨立工作階段跑一件。 |
| B4 套件 | `t17v`、`t17x`、`t180` | 套件缺漏時等待，相容節點就緒後領件。同一 attempt 重送保留附件 ID，新 attempt 使用新 ID。MCP 驗證本機安裝、租約下載與不相符的拒絕。 |
| B5 治理與保留 | `t17w`、`t17y` | 批次升級逐目標回執，重新套用保留已建草稿。撤銷阻擋新任務並取消相依執行。清理保留版本摘要、任務快照中繼資料及下發紀錄。 |

## 真實 Codex 載入

隔離 Herdr 分頁 `t181` 以新版 MCP 宣告文字能力、領件、回報 `loaded`、使用授權工具並完成。測試再向 Gateway 讀取同一 attempt 的載入回執與任務快照，核對摘要相同；結果內容含 Harness 指定的驗收標記。

- Task `task-aYKig8lQgC7ARs45sqXhaPPZS6uIbIBfP4fDnXerL78`
- Attempt `attempt-t_yw24o7pTk2ixMzVI0z7_IEq0YkIFIYUHZHiGxHD4o`
- Manifest SHA-256 `1dd746276beb255e33f9c608f9edddef7c1ec5519447fcd66e45c06726c77176`

套件流程使用合成宿主及可重跑的 HTTP／stdio 驗收。日常操作見[管理指南](../../guides/agent-resources.md)，外部 Worker 的過關步驟見[接線指南](../../guides/worker-mcp.md)。

## 最終整合結果

2026-12-01 驗證程式版本 `3ebbda4`。各波的 Gateway、管理台及 Worker 已在同一功能分支整合。

| 驗證 | 結果 |
| --- | --- |
| `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL 後執行 `go test ./... -count=1` | 通過。涵蓋新資源、套件、撤銷、保留和既有 A2A／送件授權。 |
| `bash integration/run.sh all` | A2 節點直連、A4 外部 Worker、PT 三租戶均通過。Compose 測試環境於結束時清除。 |
| `npm --prefix ui run build` | 管理台、共用元件及 starter 建置通過。資源庫按需載入。 |
| 隔離 Gateway 搭配 Chrome | `ui/scripts/agent_resources.py`、`ui/scripts/company_agents.py` 及具名 OIDC 的 `ui/scripts/wb02_snapshot.py` 均通過。涵蓋桌機、390px、鍵盤操作、委派與雙人覆核。 |
| 服務觀察 | 18081 的健康檢查回 `ok`，原 Codex 分頁 `t17j` 仍為 live。 |

瀏覽器腳本以 `--url` 指向同源 Gateway。資源庫與公司 Agent 測試讀取隔離服務的 `GATEWAY_ADMIN_TOKEN`。WB-02 可傳 `--gateway-bin` 指定建置完成的 Gateway，並用 `GATEWAY_DATABASE_URL` 啟用獨立資料庫。
