# 07: Provider 模型、價格與成本

**對應需求：** ST-06

**What to build:** 模型只走 Provider／Model。價格版本掛在 Provider 模型上；成本、帳本、收據只有單一來源。

**Blocked by:** [04](04-workspace-project-scope.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 2 項。

**Status:** todo

- [ ] 刪除 Project 層級 v1 模型登錄（`/v1/admin/projects/{p}/models...`、`gateway_models` 的舊語意）、`legacyProviderModelAllowed`、`requireLegacyProviderModel`、`modelLegacyWait`。
- [ ] Provider 路由改為 `/v1/admin/providers/...`，新增 `PUT /v1/admin/providers/{provider_id}/models/{model_id}/prices`；`model_prices.go` 改以 Provider 模型為鍵。
- [ ] `costs.go` 刪除 `legacy_model` 來源與對應表 JOIN；成本依 Workspace、Project、Key 譜系、Agent、期間查詢。
- [ ] Workspace Provider 授權與 `/v1/admin/workspaces/{ws}/models` 改到新路徑。
- [ ] 同一 Project 的成本、帳本、統計對帳測試；不同幣別分列。
- [ ] 基線 schema 的「模型與成本」分區定稿。
