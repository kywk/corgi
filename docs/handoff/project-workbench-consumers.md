# 專案工作台切換｜消費端交接

供 Gateway、宿主與 QA 負責人共同填寫切換證據。正式切換日期、租戶名稱與 Key 輪替窗口由各服務負責人確認。以下是待執行的演練。

## 從既有服務建立對照

每筆記錄包含宿主、舊 Project／Workspace 組合、新 Workspace／Project 識別碼、原 Key ID、已發布的直呼 Agent ID、選用的 Group ID、責任人與回切方式。記錄 Key ID 即可。先保留既有直呼 Agent，待同一組回歸通過後再單獨啟用 Group。對照表出現一對多或授權變寬時，由租戶負責人確認再切換該筆。

| 對象 | 既有證據 | 開工時重播的重點 |
| --- | --- | --- |
| Bloodhound、Charlotte、LADDI | [三租戶 fixture](../../integration/testdata/product-tenants.json)、[PT 驗收指南](../guides/product-tenant-acceptance.md) | 三者原本均可使用名稱為 qa 的 Workspace。先以完整舊組合區分，再核對每個專案的模型、費率、Worker、Skill 版本、Key 與私有資料授權。 |
| Whippet | [交接與現行指南入口](whippet-corgi.md) | 保留原 task ID、取消與核准語意、報告關聯、回呼權限與冪等處理。 |
| Recruitment | [宿主接入交接](recruitment-corgi.md) | 分別驗證 Flashlight／Elite 的 Project Key 與業務 Agent，確認結果仍由原擁有者讀取。 |

## 一次切換的證據

1. 在隔離環境先跑舊版基線，保存版本、fixture、任務數、分配 revision 與費用總額。執行方式見 [integration runner](../../integration/README.md)。
2. 對同一批 fixture 套用遷移兩次，對照表、授權集合與計量筆數須一致。以相同使用者 ID 交換不同租戶 Key，驗證跨租戶讀取仍回 404。
3. 用舊客戶端探索、送件、等待結果。模擬第一次回應遺失後重送，核對只有一件工作。切換前已接受的工作應依原始快照完成或取消。
4. 用新版 Project 分別直呼與經 Group 呼叫。讓首選 Provider 逾時，逐筆核對 attempt、工作結果與已知／待對帳費用，記錄模型實際接收狀態未知的路徑。
5. 回切該租戶，重讀切換期間的 task ID、結果與帳本，再以舊版送一件新工作。核對撤銷的 Key 與權限仍然失效。以時間、範圍、版本、差額和重播結果交付 QA；若出現跨租戶可讀、遺失工作或重複結算，停止擴大切換範圍。

## PW01 舊宿主基線

在 `07b09a9` 以 `./integration/run.sh PT` 啟動隔離 Compose、Gateway 與 PostgreSQL，`TestPTFixture` 和 `TestPTProductTenants` 全部通過。涵蓋三個合成租戶的範圍隔離、回應遺失與宿主重啟、接續工作、模型預算、單一 Project 的 Skill 發布與還原，以及取消、撤權與宿主回退。PW02 回填後應以同一入口比對。Whippet、Recruitment 與正式租戶的實際切換窗口仍待部署方提供。
