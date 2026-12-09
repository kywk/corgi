# 單軌重建實作計畫

依[規格](spec.md)與[介面設計](interfaces.md)分波推進。沒有部署順序、資料轉移或退回計畫：任何環境都以 Flyway 從空資料庫重建。

## 分支與整合

- 整合分支：`feature/single-track`（以 `develop` 為基準）。ticket 分支：`feature/single-track-tNN`，工作樹在 `~/workspace/worktrees/corgi/<分支>`。
- 每波結束，PM 把 ticket 分支合併到整合分支並做整合檢查：`go build ./...`、`go vet ./...`、已合併範圍的套件測試、管理台建置。
- 重建期間整合分支允許「尚未輪到的領域測試失敗」，但失敗清單必須記在[驗收紀錄](acceptance.md)並對應到負責 ticket；每波失敗數只能下降。
- 01–16 完成後合併回 `develop`；之後 `V1__baseline.sql` 凍結，新 schema 變更一律新增 Flyway 版本檔。

## 波次

| 波次 | Ticket | 目標 | 退出條件 |
| --- | --- | --- | --- |
| W0 | 01 | 單軌契約凍結 | 契約測試通過；後續 ticket 不再討論路由與欄位 |
| W1 | 02 | Flyway 與基線 schema；Gateway 不再自行遷移 | 空資料庫 `migrate`／`validate` 成功；`go build ./...` 通過；失敗測試清單建檔 |
| W2 | 03、04、10；13 開工 | 授權、範圍、節點單軌 | 對應領域測試通過；範圍解析共用入口登記 |
| W3 | 05、06、07、08 | 治理、消費端、模型成本、Agent 發布改掛新範圍 | 對應領域測試通過；治理功能行為與 CG-01～CG-23 一致 |
| W4 | 09、11、12；13 對接 | 資源政策、Rudy、查詢與事件 | Gateway 全部套件測試通過 |
| W5 | 13 收尾、14、15 | 管理台、examples、integration | 管理台建置與測試、examples、端到端案例通過 |
| W6 | 16 | 文件、殘留檢查、完整驗收、合併回 `develop` | [驗收紀錄](acceptance.md)完成 |

## 基線 schema 修改規則

- `V1__baseline.sql` 以 `-- section: <領域>` 分區，各分區只由[分工任務](delegation.md)指定的 ticket 修改。
- 跨分區外鍵（例如任務指向 Project）由引用方的 ticket 加入；被引用方不得改主鍵形狀，必要時先請 PM 協調。
- 合併衝突由後合併者解決，解完後在空資料庫重跑 `scripts/flyway.sh migrate` 確認。

## 驗收環境

- 本機：隔離 PostgreSQL 16（容器），`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB` 權限；Flyway 以 `scripts/flyway.sh` 執行。
- 整合：`integration/` 的 compose 從空資料庫啟動，`flyway` 服務成功後才啟動 Gateway。
- 實機或共用環境的驗收記為「尚待環境驗證」，依 `local/` 入口另行執行；不得在共用環境執行 `flyway clean`。

## 風險

| 風險 | 對策 |
| --- | --- |
| 範圍改鍵牽動大量查詢，整合分支長時間不綠 | 02 先做機械改名保持可建置；03／04 優先並登記共用範圍入口；失敗清單逐波下降。 |
| 05–08 同時修改 `projects.go`、`auth.go`、`tasks.go` | [分工任務](delegation.md)指定檔案主責與合併順序。 |
| 13 管理台在 API 尚未落地前開發 | 只依 01 的 fixture 開發；收尾時以真實 API 跑 smoke。 |
| Flyway 範本資料庫在並行測試競爭 | advisory lock＋以遷移內容雜湊命名範本；範本建立後不再連線。 |
| 契約在實作中被迫調整 | 只能由 01 的契約主責修改並通知受影響 ticket；記入驗收紀錄的決策紀錄。 |
