# 03: 授權單軌

**對應需求：** ST-05

**What to build:** 只保留工作台角色與「動作 × 範圍」授權；刪除 v1 角色與換算。管理端身分只有 OIDC 會話與 bootstrap 憑證，Key 只有消費端用途。

**Blocked by:** [02](02-flyway-baseline.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 4、5、11 項。

**Status:** todo

- [ ] 刪除 `RolePlatformAdmin`、`RoleProjectAdmin`、`RoleProject`、`RoleOperator`、`RoleAuditor`、`adminRoles` 與 `workbenchLegacyGrants`、session `legacy_scopes`；`g.route` 的授權參數改為工作台動作。
- [ ] 角色指派路由改為 `/v1/admin/role-assignments/...`、`/v1/admin/effective-permissions`；`grant-revocations` 併入角色指派撤銷。
- [ ] `AdminToken` 改名並限定為 bootstrap 用途；`project_admin` Key 移除，核發只接受 `purpose: consumer`。
- [ ] 契約的角色測試表通過；每個角色至少一個跨 Workspace 拒絕測例。
- [ ] 基線 schema 的「授權」分區定稿。
