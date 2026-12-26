# Corgi 專案工作台

管理台以 [OpenAPI v1](../../contracts/openapi-v1.json) 為準。上游 Agent 與群組的發布和啟停使用雙人覆核，Skill 與 Harness 由單人發布，掛載到 Agent 後隨 Agent 版本覆核。

<!-- impeccable:product-schema 1 -->

## Platform

Web 管理台。公司集中管理外部 Agent 與其 Skill、Harness，讓各團隊以 Project 為單位提供穩定的 Agent 調用入口。桌面支援日常配置、比較與調查，手機支援查閱與必要操作。採 A「專案工作台」，從監控與任務歷程追查改派結果。

## 範圍與呼叫規則

- Workspace 代表團隊，包含多個 Project。Project 開放已發布的 Agent 或 Group，消費端以該 Project 的授權呼叫。Gateway 以 Workspace 與 Project 共同界定授權、任務與歷史查詢。
- 模型由 Agent 自行連線，Corgi 不管理 Provider 與模型。
- Skill 與 Harness 掛載在 Agent 上並固定版本。變更掛載要經雙人覆核才對消費端生效。Group 使用各成員自己的掛載。[掛載規則](../../docs/guides/agent-resources.md)
- Workspace 管理 API Key 與逐專案授權。管理者可分別啟停專案、Agent 與 Group。

## 角色

| 角色 | 範圍 | 使用者能完成的事 |
| --- | --- | --- |
| superadmin | 全平台 | 管理工作區、管理者帳號與成員，並擁有 workspace admin 的全部權限。系統保留至少一位。 |
| workspace admin | 工作區 | 管理專案、Agent、資源、預算、消費端 Key 與發布。 |
| audit | 工作區 | 查閱稽核事件與費用。 |
| member | 工作區 | 沒有工作區權限，只取得另外指派的專案角色。 |
| project admin | 專案 | 管理指定專案的 Agent、Group、資源與發布。 |

身分、動作與範圍由服務端驗證。

## 核心旅程

從總覽選範圍，建立上游 Agent、掛載資源、送交覆核，再以授權用戶端探索發布別名。執行後從專案、發布目標及上游嘗試三個角度核對結果。改派成功時仍可追查前次失敗。管理權限、消費端授權和上游憑證分別驗證。

[工作台與驗收](DESIGN.md) · [系統規格](../../SPEC.md) · [執行監控](../../docs/requirements/agent-monitoring/spec.md)

## Gateway v2 雙面架構

總覽區分 Control Plane 管理與 Data Plane 呼叫。管理 API 沿用同源 /v1/admin。Agent 與群組的對外名片依專案正式 ID 和發布別名組成，MCP URL 由專案共用。直連 Agent 的上游名片只供管理設定。對外網址預設採瀏覽器來源，有設定 `GATEWAY_PUBLIC_URL` 時改用該網址。管理台在執行時向 Gateway 讀取，不需要重新建置。網址不代表已發布或取得權限，請以消費端探索結果為準。
