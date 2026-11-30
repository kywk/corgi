# 執行節點分工任務

各角色依[實作計畫](implementation.md)的前置條件接手。共同介面的變更先由整合者更新契約，再通知兩端。以下為預定分工。

| 角色 | 任務與寫入範圍 | 交接成果 |
| --- | --- | --- |
| 整合／架構 | N0、N5、N6；contracts、README、架構與追蹤文件 | 向核心、runtime 與 MCP 提供相同的配置、租約、用量與錯誤範例；彙整 Manager 評估與最終驗收紀錄。 |
| Gateway 核心 | N2 服務端；根目錄 Go、migrations 及對應測試 | 交付能力匹配、隔離、冪等用量交易、舊節點回歸結果，供 runtime 對接。 |
| Runtime／部署 | N2 節點端、N4；runtime、deploy、角色快速指南 | 交付模型路由、兩角色啟動入口及復原流程；向 QA 提供本機與 lab-masa 的設定樣板。 |
| Agent 整合 | N3、N5 的 adapter 指南與範例；新增 MCP 入口、skills、examples | 提供共用 Skill、客戶端接線與自訂 Worker 可執行範例；以生命週期契約對接 runtime。 |
| QA | N1、N6 驗證；Playwright 測試、專案內 runner 與測試相依 | 提供 Whippet 相依盤點、隔離環境重現步驟、跨主機來源紀錄與三個客戶端的結果。 |

N0 與 N1 可並行。N0 完成後，核心與 runtime 依契約實作 N2，Agent 整合可同步進行 N3。實機驗收需取得可用的 lab-masa 節點憑證、本機 provider 存取權及可保存結果的測試 Project。
