# SP8 驗證入口與復原

[驗收標準](acceptance.md) · [工作包](tasks.md)

## 驗證入口

- Corgi 依 [SP7 驗證方式](../verification.md)、[部署說明](../../../../deploy/README.md)及[三語範例](../../../../examples/subproject/README.md)。重建前核對 Flyway 目標、映像 revision 與憑證鏈，先用隔離資料演練。契約變更時同步重跑 Go、Java、Node.js、雙 OpenAPI 及相應整合案例。
- CP 依後端 service/lib/README.md、docs/cowyao/runbook.md，跑 CorgiSdkCompatibilityTest、CorgiGatewayTest、CorgiGatewayLiveTest、CorgiAnswerLiveTest、CowyaoGoldenReplayTest。依 service/pom.xml 分開選 corgi-live 和 golden-live 且移除排除標籤。前端跑客服單測、建置與瀏覽器流程，關閉模擬回應，確認真實請求抵達後端。
- 惠比特先查 third_party/corgi-sdk-go/VENDORED.md、services/server/go.mod、docs/requirements/agent-access/acceptance.md。驗內附 SDK、工作區對帳、Server 及前端，保留真實工作區與 Corgi 管理畫面交叉比對。舊測試若只期待 SP6 拒絕，改驗 SP7 成功及越權拒絕兩路。
- 用目標環境私人入口取得實際命令與部署目錄。命令執行前核對來源及目前參數。測試結果沒有案例、只命中 mock 或被標籤排除時列為未驗。

## 切換順序

1. 保存現行映像、路由、設定、資料庫及常駐程序清單，驗備份可讀並於隔離處還原。檢查新舊服務的背景工作、回呼與金鑰沒有交叉。
2. 新環境以隔離入口完成 AC25–33。若本機節點資源互斥，先排空舊工作，保留啟動設定及復原能力，再啟動新節點。不得同一節點雙重登入。
3. 暫停舊入口的新件及背景派工，列出未結案與已完成未回寫項目，等待排空或逐筆對帳。保存最終一致備份。先切 Gateway，再切下游後端及 Web，核對實際服務目標後才恢復新流量。
4. 複驗管理操作、串流、工作區映射與任務路徑。檢查新舊系統均無重複排程或接單。保持兩台新 Manager 常駐，保留舊資料與設定，僅清理本批暫存和一次性測試權限。

## 停止與復原

遇到錯庫、權限外洩、錯誤模型、重扣、無法對帳或必驗失敗，停止該批放行。切換前保留原入口；切換後先阻止新系統繼續接單，保存未結任務、費用及稽核，禁止跨環境重送。依原清單恢復舊節點身分、舊 Gateway 與配套資料庫、下游服務及路由。核對版本、權限、健康、查回與費用後再恢復舊流量。保留新環境供查核，不在原庫覆蓋還原或把新資料回填舊庫。

## 私人驗收紀錄範本

每次執行建立獨立紀錄。原始紀錄與真實識別碼留在 Git 忽略的私人目錄。

| 案例及組合 | 版本與時間 | 操作及預期 | 實際結果與證據位置 | 狀態 | 主責與補驗 |
| --- | --- | --- | --- | --- | --- |
| ACxx／消費端／系列 | 來源、映像與 SDK 摘要 | 角色及入口 | 業務 ID → taskId → attempt → 模型、終態及費用 | 未驗 | 首次異常、修正版本 |

狀態採未驗、通過、失敗、受阻、排除。首次與補驗分列，不重複累計。公開摘要只列通用版本、案例統計、已知缺口與下次起點。交接寫明最末通過批次、服務存續、復原點和待辦。
