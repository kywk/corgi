# Corgi 專案工作台

管理台以 [OpenAPI v1](../../contracts/openapi-v1.json) 為準。Agent、Group 與專案啟停使用雙人覆核，Skill 與 Harness 由單人發布，掛載到 Agent 後隨 Agent 版本覆核。

<!-- impeccable:product-schema 1 -->

## Platform

Web 管理台。公司集中管理外部 Agent 與其 Skill、Harness，讓各團隊以 Project 為單位提供穩定的 Agent 調用入口。桌面支援日常配置、比較與調查，手機支援查閱與必要操作。2026-12-03 選定 A「專案工作台」，整合 B 的逐次路由演練與備援追查。

## 範圍與呼叫規則

- Workspace 代表團隊，包含多個 Project。Project 開放已發布的 Agent 或 Group，消費端以該 Project 的授權呼叫。Gateway 以 Workspace 與 Project 共同界定授權、任務與歷史查詢。
- 模型由 Agent 自行連線，Corgi 不管理 Provider 與模型。
- Skill 與 Harness 掛載在 Agent 上並固定版本。變更掛載要經雙人覆核才對消費端生效。Group 使用各成員自己的掛載。[掛載規則](../../docs/guides/agent-resources.md)
- Workspace 管理 API Key 與逐專案授權。管理者可分別啟停專案、Agent 與 Group。

## 角色

| 角色 | 範圍 | 使用者能完成的事 |
| --- | --- | --- |
| superadmin | 工作區 | 管理工作區、管理者帳號與成員，並擁有 workspace admin 的全部權限。系統保留至少一位。 |
| workspace admin | 工作區 | 管理專案、Agent、資源、預算、消費端 Key 與發布。 |
| audit | 工作區 | 查閱稽核事件與費用。 |
| member | 工作區 | 沒有工作區權限，只取得另外指派的專案角色。 |
| project admin | 專案 | 管理指定專案的 Agent、Group、資源與發布。 |

身分、動作與範圍由服務端驗證。

## 核心旅程與交付判準

| 旅程 | 使用者可驗收的結果 |
| --- | --- |
| 登入與選範圍 | 經企業身分登入後返回獲授權的深連結，右上角列出可用 Workspace；撤權、會話失效或登出後清除先前可見的資料。Gateway 直接向 LDAP 驗證帳密，依對應的管理者帳號套用授權。 |
| 供應與配置 | 同一 Project 可同時發布兩個 Group 與一個獨立 Agent；可查出每個目標綁定及引用的實際資源。 |
| 調度與工作 | 注入主要 Agent 逾時可追到後續成員、模型及工作 ID；直呼保持指定 Agent。可從工作清單一路追查當次快照與現況差異。 |
| 營運與成本 | 期間、範圍、樣本數與單位可辨認；模型用量費、成功任務費和待對帳預留分列，依幣別呈現。可追查帳本、席位與政策阻擋。 |
| 版本與品質 | 能比較生效值、草稿、覆核結果、發布與專案分配；試跑有隔離案例、成本上限與歷程。停用或封鎖後可查出受影響的目標。 |
| 消費端與稽核 | 一次顯示新 Key，輪替支援新舊並行，撤銷可驗證。指定稽核人員可查出變更者、範圍、前後差異及時間；匯出受獨立授權控制。 |

記錄使用者完成任務所需時間、範圍誤選、未完成步驟及原因，以首輪操作建立基準。原型的費率、模型回報、會話與工作皆為合成資料。正式功能以服務端契約、實際讀寫及權限驗收為交付依據。[設計規範](DESIGN.md) · [功能規格](../../SPEC.md)

## Gateway v2 雙面架構

總覽區分 Control Plane 管理與 Data Plane 呼叫。管理 API 沿用同源 /v1/admin。Agent 與群組的對外名片依專案正式 ID 和發布別名組成，MCP URL 由專案共用。直連 Agent 的上游名片只供管理設定。對外網址預設採瀏覽器來源，有設定 `GATEWAY_PUBLIC_URL` 時改用該網址。管理台在執行時向 Gateway 讀取，不需要重新建置。網址不代表已發布或取得權限，請以消費端探索結果為準。
