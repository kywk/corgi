# 專案工作台｜消費端交接

供 Gateway、宿主與 QA 負責人填寫各宿主的接入與驗收證據。正式上線日期、租戶名稱與 Key 輪替窗口由各服務負責人確認。

## 宿主接入記錄

每筆記錄包含宿主、Workspace／Project 識別碼、Key ID、已發布的直呼 Agent ID、選用的 Group ID 與責任人。記錄 Key ID 即可，不記錄 Key 內容。先確認直呼 Agent 的回歸通過，再單獨啟用 Group。

| 對象 | 既有證據 | 接入時驗證的重點 |
| --- | --- | --- |
| Bloodhound、Charlotte、LADDI | [三租戶 fixture](../../integration/testdata/product-tenants.json)、[PT 驗收指南](../guides/product-tenant-acceptance.md) | 三者各有自己的 Workspace／Project。逐一核對模型、費率、Worker、Skill 版本、Key 與私有資料授權，並確認其他租戶無法讀取。 |
| Whippet | [交接與現行指南入口](whippet-corgi.md) | 保留原 task ID、取消與核准語意、報告關聯、回呼權限與冪等處理。 |
| Recruitment | [宿主接入交接](recruitment-corgi.md) | 分別驗證 Flashlight／Elite 的 Project Key 與業務目標，確認結果仍由原擁有者讀取。 |

## 一次接入的證據

1. 在隔離環境以 [integration runner](../../integration/README.md) 跑 PT 案例，保存版本、fixture、任務數、分配版本與費用總額。以相同使用者 ID 交換不同租戶 Key，驗證跨租戶讀取回 404。
2. 以宿主探索（`GET /v1/targets`）、送件（`POST /v1/tasks`）、等待結果。模擬第一次回應遺失後重送，核對只有一件工作。
3. 以 Project 分別直呼與經 Group 呼叫。讓首選 Provider 逾時，逐筆核對 attempt、工作結果與已知／待對帳費用，記錄模型實際接收狀態未知的路徑。
4. 撤銷 Key 後，核對探索、讀取與重送皆回 401。以時間、範圍、版本、差額與重播結果交付 QA；出現跨租戶可讀、遺失工作或重複結算時，停止擴大接入範圍。

## 尚待環境驗證

| 範圍 | 待驗證據 |
| --- | --- |
| 正式租戶 | 已簽認的 Workspace／Project／Key／Agent 清單、輪替與撤權時效、在途租約、未決預留、帳期與收據勾稽。 |
| 企業 IdP | 實際 OIDC／LDAP 群組 claims、角色與 Workspace 映射、群組移除、會話撤銷與生效時效。 |
| 外部宿主 repo | Bloodhound、Charlotte、LADDI、Whippet、Recruitment（Flashlight／Elite）的部署版本、實際宿主 client、原使用者與回呼權限、領域結果儲存及站點簽認。 |
| 實際上游 | Provider／MCP Manager、獨立 Worker 與宿主的實際配置、未知結果與費用對帳。 |
