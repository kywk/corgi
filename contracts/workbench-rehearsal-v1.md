# 專案工作台隔離調度演練 v1

演練使用 PW06 的候選選擇與備援判定，以及 PW07 的發布版本、有效資源與隔離授權。Gateway 以唯讀方式檢查 Project 併行額度、模型請求額度及單筆模型請求的費用硬上限，再以合成送達證據完成演練。演練路徑的模型、工具與節點呼叫次數皆為零，寫入範圍限演練紀錄、演練專用的輪流分流游標及稽核事件。 [消費端調度](workbench-dispatch-v1.md) · [Workbench 發布與版本試跑](project-workbench-publication.md)

## 端點與授權

`R` 代表 `/v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/rehearsals`。每次請求均需具名管理身分與對映後 scope 的 `agent.evaluation.read`，送出另驗 `agent.evaluation.run`。Workspace 配置管理者、Workspace 管理者及其他具有效 `evaluation.run` 指派的管理者透過同一組 Workbench 授權橋接。對映後的既有 Project／Workspace 組合須列在 `GATEWAY_ADMIN_CONFIG.evaluation_scopes`。空清單停用演練。未認證回 `401`，角色或動作不足回 `403`，越界、未列入隔離 scope 或查無資源回 `404`。

| 方法與路徑 | 行為 |
| --- | --- |
| `GET R/targets` | 回傳目前 `publication_revision`、`can_run` 及已發布的 `targets`，包含目標型別、策略、成員順序。尚未發布時版本為 `0`、目標為空陣列。候選在送出時重新判定。 |
| `POST R/runs` | 送出 `target`、`publication_revision`、`fault` 及 `idempotency_key`。回 `201` 與完整紀錄，執行類型為 `rehearsal`。只接受指定欄位。 |
| `GET R/runs` | 回傳同一 Project 的演練摘要，依建立時間及 ID 由新到舊。`limit` 預設 50，上限 200。以回傳的 `next_before_run_id` 作為下一頁的 `before_run_id`。 |
| `GET R/runs/{run_id}` | 回傳指定紀錄及所有候選列。授權與隔離設定在讀取時重新檢查。 |

發布版號不符回 `409 version_conflict`，當前清冊查無目標回 `404`。同一操作者在同一 Project 以同一冪等鍵送出相同目標、版本和情境時會取得原紀錄。改變意圖回 `409 idempotency_conflict`。輪流分流按 Project、Group 及發布版本獨立推進，每筆已儲存的演練只推進一次。

## 路徑及費用

| `fault` | 已通過候選與額度判定後的行為 |
| --- | --- |
| `normal` | 模擬第一個可用 Agent 成功。 |
| `first_connect_timeout` | 第一個可用 Agent 模擬上游連線逾時並確認未送達。Group 接著選路，Agent 直呼到此為止。 |
| `all_connect_timeout` | 每個走到送達階段的候選都模擬連線逾時並確認未送達。 |
| `response_timeout` | 模擬回應逾時且送達未知。結果為 `unknown`，選路停止。 |

`candidates` 依該次調度順序包含所有發布成員。略過列記錄 `reason_code`，後續未輪到的成員標為 `not_reached`。通過候選選擇的列保存當次實際 Provider／Model、公司／分配／模型／政策版號，以及適用的資源中繼資料。額度限制會留下 `blocked`。發布更新後，歷史仍可查到當時的路徑與版本。

`cost_state` 為 `not_incurred`、`released`（確認未送達）或 `unknown`（可能已送達）。`unknown` 以當時生效費率和輸入／輸出上限計算單筆 `pending_cost_ceiling`，有費率時同時保存 `price_version`。欠缺生效費率時上限為 `null`。上限是演練估值，正式帳本、收據及成功任務費由正式執行路徑管理。

Migration 033 儲存演練成果及隔離游標。`evaluation.rehearsal.run` 稽核事件保存具名操作者、對映後 scope、目標、發布版本、情境、結果及對應的演練 ID。 [OpenAPI](openapi-v1.json)

設定專用 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 後，可執行 `go test -race -count=1 -v ./internal/gateway -run 'TestPostgresPW09WorkbenchRehearsal'`。
