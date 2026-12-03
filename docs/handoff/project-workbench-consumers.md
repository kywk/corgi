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

在 `dbff2b5` 以 `./integration/run.sh PT` 啟動隔離 Compose、Gateway 與 PostgreSQL，`TestPTFixture` 和 `TestPTProductTenants` 全部通過。涵蓋三個合成租戶的範圍隔離、回應遺失與宿主重啟、接續工作、模型預算、單一 Project 的 Skill 發布與還原，以及取消、撤權與宿主回退。PW02 回填後應以同一入口比對。Whippet、Recruitment 與正式租戶的實際切換窗口仍待部署方提供。

## PW10 隔離升級與回切

從候選版儲存庫根目錄執行一次。

```sh
./integration/pw10.sh upgrade
```

需有 `dbff2b5` 的 Git 物件、Go 1.23 以上與 Go 模組快取或下載環境，以及可存取的 Linux amd64／arm64 Docker Engine 和支援 `up --wait` 的 Compose。Docker 須可掛載主機的暫存建置目錄。首次需要取得 `postgres:16` 映像。入口沿用 Compose 新建專用 PostgreSQL，驗收容器與 PostgreSQL 經私有 Unix socket 通訊，兩個 Gateway 各自在同一驗收容器內依序啟動。所有工作、使用者、管理憑證、加密金鑰、模型使用量及費率均為合成 fixture。入口自行設定 PostgreSQL 連線並清理本次的 Compose 服務與 volumes。

1. 從 `dbff2b5` 原始碼建置舊 Gateway，以 v1 HTTP 建立 Bloodhound、Charlotte、LADDI 的合成 Project、同名 `qa` Workspace、Agent 分配、Key 與工作。一筆舊工作模擬 Gateway 已受理但宿主遺失回應，再以原操作重送。保存工作、結果、attempt 與按幣別結算的帳務。
2. 停舊版並啟動目前候選版，在同一資料庫套用 `028` 至 `033`。以同一 manifest 及同一 `as-of` 明示執行兩次 `workbench-backfill`，比較完整報表與 SHA-256。核對各舊複合範圍的映射、Key ID、可見 Agent、工作、attempt、成功費與模型收據，並檢查未認領 Workspace 例外。
3. 在候選版用舊 Key 及舊入口驗同鍵同內容回原 task ID、改內容回 `409`、其他使用者、Project 及未授權 Workspace 回 `404`。比對 v1 與工作台讀取的工作和帳務。試行工作走候選版的 `POST /v1/tasks`，由合成直連 Worker 完成。每筆完成工作只產生一筆 TWD 125 最小貨幣單位的成功費及一筆 USD 60 micros 的模型收據。試行結束前撤銷同範圍的另一把 Key。
4. 停候選版，重新啟動同一個 `dbff2b5` 執行檔，直接使用已展開的資料庫。比較 migration 記錄、試行工作的原 task ID、結果、attempt、稽核及帳務明細與彙總。送件與 finish 重送後核對帳務差額為零，驗證候選版撤銷的 Key 仍回 `401`。以舊入口恢復送件與重送，再驗證舊版撤銷原 Key 後的探索、讀取與重送皆回 `401`。

`dbff2b5` 的 `internal/gateway/gateway.go` 中，`migrate` 逐一讀取執行檔內嵌的 `001` 至 `027`，以版本精確查詢 `gateway_schema_migrations`。因此該 reader 容許表中已有較新的 migration 記錄。演練採單一 Gateway 寫入者，於工作結算後切換程序，範圍為 v1 直呼、既有 `node_direct` 模型及授權設定。工作台 Provider 專屬模型、具型別的寫入與 Group 調度須另驗可回切的設定與操作範圍。

請保存完整測試輸出，包含舊版與候選版 SHA、候選 Gateway 原始碼是否有工作樹變更、PostgreSQL cluster ID、兩次報表雜湊、範圍／Key ID、task／attempt／收據與帳務差額。三階段都通過且退出碼為 `0` 才能記為完成。整合者已在 PostgreSQL cluster `7714982772284461093` 完成 `dbff2b5 → 124b0c0 → dbff2b5` 三階段驗收，涵蓋 migration 033。兩次回填報表的 SHA-256 均為 `358a39736e94579cb5d5da91c212c0c93d7c1f5df192e79df679802682d056bc`。回切後從舊版讀回試行工作 `task-1DDdDVIwGxeI7AfGVkeobCTCRN-W-8k8oXIKYhfObhs` 與原收據，重送帳務差額為零，已撤銷 Key 持續回 401。

站點放行證據待補。

| 範圍 | 待驗證據 |
| --- | --- |
| 正式租戶 | 已簽認的實際範圍／Key／Agent 對照、輪替與撤權時效、在途租約、未決預留、帳期與收據勾稽，以及各租戶的切換窗口與回切結果。 |
| 企業 IdP | 實際 OIDC／LDAP 群組 claims、角色／Workspace 映射、群組移除、會話撤銷與生效時效。 |
| 外部宿主 repo | Bloodhound、Charlotte、LADDI、Whippet、Recruitment（Flashlight／Elite）的部署版本、實際宿主 client、原使用者與回呼權限、領域結果儲存及站點簽認。 |
| 實際上游 | Provider／MCP Manager、獨立 Worker 與宿主的實際配置、未知結果與費用對帳。 |
