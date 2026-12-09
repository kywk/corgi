# 16: 文件、規則與完整驗收

**對應需求：** ST-12、ST-13

**What to build:** 文件只描述單軌產品；完成全 repo 殘留檢查與完整驗收，合併回 `develop` 後 `V1__baseline.sql` 凍結。

**Blocked by:** 01–15

**Status:** 文件完成，待驗收（完整驗收由測試 worker 執行，合併由 PM 處理）

- [x] `TestOpenAPIV1MatchesRoutes` 恢復嚴格比對並通過。
- [x] 刪除或改寫：`docs/requirements/project-workbench/integration.md` 的舊對映、各規格相容與升級段落、`consumer-governance/implementation.md` 的部署順序與退回、`docs/handoff/consumer-governance.md` 的部署前待辦、`docs/company-agent-cutover.md`、`docs/migration-agent-interop.md`（若只描述轉移）、`docs/guides/` 中的舊路徑。
- [x] `AGENTS.md` 的 Flyway 規範與單軌規則已存在且與實作一致（本目錄開工時已寫入，收尾時核對）。
- [x] 殘留檢查：依[驗收紀錄](../acceptance.md)的指令與允許清單，結果記錄於驗收紀錄。
- [ ] 完整驗收：空資料庫 `scripts/flyway.sh migrate`、`go test -race -p 1 ./...`、管理台建置與測試、integration 端到端案例；區分通過、略過、尚待環境驗證。
- [ ] 合併回 `develop`，清除工作樹與分支，更新[交接文件](../../../handoff/single-track.md)。
