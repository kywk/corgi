# 05: Project 設定與 Key 治理改掛新範圍

**對應需求：** ST-09、ST-12（治理過渡）

**What to build:** Project 政策、限制、預算、狀態與消費端治理全部改用 `(workspace_id, project_id)` 與新路徑，並刪除所有過渡機制。功能行為以原 CG-01～CG-23 為準。

**Blocked by:** [03](03-authorization.md)、[04](04-workspace-project-scope.md)

**另依：**[驗收紀錄](../acceptance.md)「Ticket 01 待決事項定案」第 1、8 項。

**Status:** done

- [x] Project `policy`、`limits`、`rps_limit`、`cost-budgets`、`status`、`release-governance`、`cost-reconciliations` 改到 `/v1/admin/workspaces/{ws}/projects/{p}/...`。
- [x] Key、申請單、複核、成本警示、流量、暫停、領取、外洩、交接、閒置改到新範圍；`gateway_keys` 刪除 `role`、`workspace_ids`、`token_format`。
- [x] 刪除 `legacy_visibility`（路由、欄位、稽核原因碼、冪等與 A2A 旁路）、譜系為空的舊規則、補期限與 `cmd/consumer-key-expiry-report`、`cmd/consumer-key-report`、環境補登、`Deprecation`／`Warning` 寬限與強制日期設定、token v1 格式。
- [x] 核發時中繼資料（負責人、所屬團隊、環境）為必填，缺漏回 400。
- [x] 原治理 PostgreSQL 測試改寫後通過；只驗證過渡行為的測試刪除。
- [x] 管理台 Key 頁面的 API 呼叫由 13 接手；本 ticket 更新 fixture 讓 13 可對接。
- [x] 基線 schema 的「Key 治理」分區定稿。

`gateway_keys.lineage_id` 已設為 `NOT NULL`。任務、租約與工作流的 `key_lineage_id` 約束由 [06](06-consumer-api.md) 在其基線分區處理。
