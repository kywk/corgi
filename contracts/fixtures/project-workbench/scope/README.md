# PW01 範圍與宿主相容 fixture

從儲存庫根目錄執行。驗證器使用 Python 3.9 以上標準函式庫，讀取本目錄的合成資料與已發布的 OpenAPI，全程在本機記憶體重播。

```sh
python3 -B contracts/fixtures/project-workbench/scope/verify.py -v
```

| 案例 | 預期結果 |
| --- | --- |
| 範圍與 Key | 兩個舊 Project 都有 `qa`，對到各自的團隊。同團隊的 `alpha-qa`、`alpha-review` 各自核發 Project Key，原 `key-alpha-multi` 的兩個範圍各有一把替代 Key。跨專案或原使用者不符回 `404`，既有撤銷和過期 Key 回 `401`。持合法舊 Key 的原使用者仍可從 v1 查閱 `unclaimed` 的舊任務，該 Key 暫無新版授權。 |
| 在途與重跑 | 對同一份合成來源投影兩次，筆數及資料相同。執行中的 `task-alpha-running` 仍綁原始 `attempt-alpha-1`、租約 v2 與低於現行配置的送件版本。`task-alpha-historical` 的快照保持 `null`。 |
| 收據與稽核 | TWD 預留 `50000` micros，含未放行 `8000` 與結果未知 `42000`。EUR 帳本的估算結算 `725` micros，成功任務費另計 `7` minor。歷史未定價保持 `null`。三筆有明確複合範圍的事件可投影，Project 層級及全域事件保留在來源範圍。 |
| 送件與版本 | `legacy_submit`、`legacy_submit_conflict` 為 HTTP v1 `POST /v1/tasks` 的 body 與預期結果。同鍵同內容以另一把有原範圍的 Key 重送兩次，皆得 `202` 與原 `task_id`。同鍵異內容回 `409 idempotency_conflict`。`policy_version_conflict` 對應 `PUT /v1/admin/projects/{project_id}/policy` 的 `409 version_conflict`。 |

`key_id` 是測試資料的憑證參照，`user_id` 代表宿主已驗證並傳給 Gateway 的身分。`proposed_submits`、`proposed_task_reads` 是供 PW02、PW06 討論的新版範圍案例。新版直呼樣本以同一業務請求取回既有工作，Group 樣本有自己的請求鍵。端點、型別與狀態碼由 PM 再凍結。把含 `target` 的 body 送到現行 v1 會得到 `400 invalid_request`。

重播驗證成對識別、原始資料、授權集合、帳本勾稽和已發布的契約形狀。Gateway、PostgreSQL 遷移、宿主 smoke 及切回演練仍需在隔離環境執行。對應測試及各宿主證據見 [PW01 交接](../../../../docs/requirements/project-workbench/integration.md#pw01-範圍與宿主相容交接)。
