# 15: integration 重整

**對應需求：** ST-12、ST-13

**What to build:** 整合驗收以「空資料庫 → Flyway → 只用 API」為唯一起點；刪除舊版基線、升級重播與退回演練。

**Blocked by:** 05、06、07、08、09、10、11、12

**Status:** done（22cac91）

- [x] 刪除 `integration/baseline/`（legacy-node、upgrade、recovery 的舊版重播）、`pw10.sh`、`pw10_upgrade_test.go`、`product_tenants_*` 舊基線、`consumer_governance_rollback_test.go`、`consumer-governance-suspended-keys.sql`；保留的告警或多實例案例搬到新位置。
- [x] 新增端到端案例：建 Workspace → 建 Project → 授權 Provider → 分配與發布 Agent → 發 Key → 送件 → 查成本與稽核；跨 Project 拒絕。
- [x] 消費端治理整合案例（事件、雙實例流量、暫停）以新範圍改寫通過。
- [x] `integration/README.md` 與 `run.sh` 只列現存案例。
