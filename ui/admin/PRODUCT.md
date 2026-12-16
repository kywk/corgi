# Corgi 專案工作台

專案的註冊審核中心讓管理者按 Access Client 比對需求、版本差異及相依資源。Mapping 建議僅供選擇，試跑證據、決策與啟用各自留存。遇到撤銷或版本衝突時，依[審核與交付設定](../../docs/guides/consumer-registration.md#審核與交付設定)核對影響。

<!-- impeccable:product-schema 1 -->

## Platform

Web 管理台。公司集中管理 LLM gateway、外部 AI Manager 與執行資源，讓各團隊以 Project 為單位提供穩定的 Agent 調用入口。桌面支援日常配置、比較與調查，手機支援查閱與必要操作。2026-12-03 選定 A「專案工作台」，整合 B 的逐次路由演練與備援追查。[核定原型](../../docs/design/agent-platform/project.html)

## 範圍與呼叫規則

- Workspace 代表團隊，可包含多個 Project。Project 開放已發布的個別 Agent 或多個 Group，下游消費端以該 Project 的身分呼叫。Gateway 以 Workspace 與 Project 共同界定消費端身分、授權、任務與歷史查詢。[實作對照](../../docs/design/agent-platform/implementation-map.md)
- 平台從 OpenAI 相容端點探索模型，亦接受透過 MCP 連線的 AI Manager 宣告模型。Provider 與模型受全域啟停以及 Workspace 授權約束。每個 Agent 綁定單一 Provider／Model，Group 管理有序備援或輪流分流。
- Agent 與 Group 均可掛載既有或專屬 Harness／Skill。直呼只解析 Agent；經 Group 時一併解析群組設定。衝突採原型的 Agent 專屬優先規則，實際版本、資源來源與政策阻擋原因須能追查。
- Workspace 管理 API Key 與逐專案授權。選取 Project 只篩選 Key 清單。管理者可分別啟停專案、Agent 與 Group，商務角色依範圍檢視遮罩後的清單。[管理規格](../../docs/requirements/project-availability/admin.md)
- 公司版本、專案分配與對外發布可各自追溯。預檢與覆核綁定具體草稿版本；正式環境擴權或改價須由另一位具名管理者核准。

## 六種角色

| 角色 | 使用者能完成的事 |
| --- | --- |
| superadmin | 管理全平台、角色指派、群組映射與會話；維護平台政策與上限，保護最後一位平台管理者。 |
| ai manager | 檢視上游目錄，授予或撤回 Provider 的 Workspace 使用權。撤權影響未來調用並留下紀錄。 |
| workspace admin | 管理指定 Workspace 的專案、資源、預算、消費端 Key、配置與發布；設定受平台上限約束。 |
| workspace manager | 在授權範圍內配置 Agent、Group、Harness、Skill，執行獲授權的演練與發布操作。 |
| business manager | 跨 Workspace 檢視統計、費用與設定細節，操作為唯讀，憑證內容維持遮蔽。 |
| audit | 查閱授權範圍的稽核事件，可依具名指派額外授予該範圍的 audit.export。 |

個人與目錄群組可各帶角色及範圍，有效權限可追溯到指派來源。正式操作由服務端驗證身分、動作與資源範圍；原型的角色切換與一鍵登入只供演示。[原型權限行為](../../docs/design/agent-platform/project-access.js) · [現行後端判定](../../internal/gateway/admin_authorization.go)

## 核心旅程與交付判準

| 旅程 | 使用者可驗收的結果 |
| --- | --- |
| 登入與選範圍 | 經企業身分登入後返回獲授權的深連結或角色首頁，右上角列出可用 Workspace；撤權、會話失效或登出後清除先前可見的資料。Gateway 直接向 LDAP 驗證帳密，依使用者識別碼與目錄群組套用授權。 |
| 供應與配置 | 同一 Project 可同時發布兩個 Group 與一個獨立 Agent；可查出每個目標綁定及引用的實際資源。 |
| 調度與工作 | 注入主要 Agent 逾時可追到後續成員、模型及工作 ID；直呼保持指定 Agent。可從工作清單一路追查當次快照與現況差異。 |
| 營運與成本 | 期間、範圍、樣本數與單位可辨認；模型用量費、成功任務費和待對帳預留分列，依幣別呈現。可追查帳本、席位與政策阻擋。 |
| 版本與品質 | 能比較生效值、草稿、覆核結果、發布與專案分配；試跑有隔離案例、成本上限與歷程。停用或封鎖後可查出受影響的目標。 |
| 消費端與稽核 | 一次顯示新 Key，輪替支援新舊並行，撤銷可驗證。指定稽核人員可查出變更者、範圍、前後差異及時間；匯出受獨立授權控制。 |

記錄使用者完成任務所需時間、範圍誤選、未完成步驟及原因，以首輪操作建立基準。原型的費率、模型回報、會話與工作皆為合成資料。正式功能以服務端契約、實際讀寫及權限驗收為交付依據。[設計規範](DESIGN.md) · [功能規格](../../SPEC.md)
