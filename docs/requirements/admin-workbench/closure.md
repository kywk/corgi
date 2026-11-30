# 管理工作台逐項驗收

交接基準為 develop 的 `8f9fb9d`。各列記錄交接後驗證，舊環境的結果見 [implementation.md](implementation.md)。

2026-12-01 以 SSH 唯讀核對 lab-masa 執行中的 Compose 服務，映像為 `corgi:lab-8f9fb9df6216`，健康狀態為 healthy。於容器內僅檢查設定是否存在，結果為 `GATEWAY_ADMIN_CONFIG` 未設定、`GATEWAY_ADMIN_TOKEN` 已設定。具名治理的 lab 驗收尚待 OIDC 註冊與具名授權。

| 設計來源 | 驗收項目 | 負責範圍 | 身分、頁面及 Gateway 查核入口 | 實作或檢查入口 | 本輪結果與證據 |
|---|---|---|---|---|---|
| WB-01／AC-01 | 全域平台首頁 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 具名平台管理者進入 A 公司概況。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | Project 與單 Workspace 範圍 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | Project 與 Workspace 具名帳號限域，跨範圍查詢回 404。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | 多重角色及授權深連結 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 授權矩陣、管理者與值班角色組合及 /corgi/ 深連結通過。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | 值班首頁 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 值班任務與撤權通過。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 稽核首頁及匯出權 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 稽核搜尋通過，匯出權仍待逐條核對。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 撤權清理 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 值班撤權通過，全範圍跨頁殘留仍待逐條核對。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 既有 V1 權杖 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | Chrome 於 OIDC 開啟及關閉時皆成功導向相容入口。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | OIDC 回呼與兩名具名管理者 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 隔離 Chrome 兩個不同 human actor 通過，lab 待 IdP 註冊與 grant。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 重建 service.env 保留設定 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 合併 ec138c4 後三項 Compose 測試通過。[部署驗收](deployment-verification.md) |
| WB-02／AC-02、03 | 目錄搜尋排序與捲動 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 1440／390 px 均保留目錄查詢、排序及捲動。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 選取詳情與鍵盤返回 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 桌機與手機返回均還原焦點，長 ID 深連結重整通過。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 空目錄建立草稿 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 建立基準 0 的草稿並重整，由另一具名管理者核准。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 身分識別、能力與啟用 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 目錄建立長 ID 並讀回；以啟用與停用資料核對搜尋排序。[驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 模型路由、模型及上限 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 實際草稿測試選擇 node_direct 並驗證模型及上限。[驗收](visual-acceptance.md) |
| WB-02／AC-02、03 | 工具、Harness 與指示 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 真實公司草稿與 Workspace 分配保存工具、Harness、領域指示及 Skill；快照僅回應合約允許欄位。[驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | Skill 繼承、零項及子集 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | Workspace 依序切換三種狀態並經 Gateway 讀回。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 關閉委派前提示 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 發布後重整，領域指示及 Skill 已回復繼承。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 費率及幣別最小單位 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | USD 12.34 保存為 1234，JPY 780 保存為 780。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 當前值與任務快照的版本、時間 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 實際任務保留公司 v1／分配 v3，當前配置為公司 v2／分配 v4；已對帳兩份時間。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 公司與分配版本及覆寫來源 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 瀏覽器對照已發布分配與公司設定，含委派開關及 Skill 來源。[WB-02 驗收](wb-02-acceptance.md) |
| WB-03／AC-04 | UTC 期間、範圍及觀測時間 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 等長前期及零基準 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 本期 16 件、前期 4 件；前期為零呈現無比較基準。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 日趨勢與含零日期 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 成功率與零分母 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 真實 Gateway 空集合驗到零完成分母。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 跨 Project 同名 Workspace 去重 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles），瀏覽器操作待驗 |
| WB-03／AC-04 | 首次等待 P95、缺樣本與排隊 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 排行排序及分頁 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 待處理事項與原因 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 待驗 |
| WB-03／AC-04 | 成本來源、異幣及未知用量 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（cost drilldown matches aggregate），瀏覽器操作待驗 |
| WB-03／AC-04 | 預算限域 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles），瀏覽器操作待驗 |
| WB-03／AC-04 | 任務下鑽及返回 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 瀏覽器核對期間、維度及任務請求；返回還原原連結焦點。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 成本下鑽及返回 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 實際明細與統計對帳，返回還原原連結焦點。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 空集合、403、未支援及查詢失敗 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 真實空集合、值班 403；瀏覽器攔截 501 與重新整理失敗檢查重試。[視覺與互動證據](visual-acceptance.md) |
| WB-04／AC-05、06 | 草稿基準及原因 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。公司與分配各從基準 0 開始 |
| WB-04／AC-05、06 | 逐欄差異與作用域 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。核對公司目錄、Project／Workspace 與欄位差異 |
| WB-04／AC-05、06 | 預檢阻擋定位 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。可從阻擋定位欄位差異與政策／模型設定 |
| WB-04／AC-05、06 | 當版核准與作者自審拒絕 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。作者及參與編輯者自審 403，撤權後舊核准不可發布 |
| WB-04／AC-05、06 | 駁回後重新編輯 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。駁回後須儲存新草稿版本再預檢 |
| WB-04／AC-05、06 | 發布者及稽核事件 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。核對具名操作者、範圍、版本及變更原因 |
| WB-04／AC-05、06 | 公司與分配兩個 revision | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。公司 revision 2、分配 revision 1 |
| WB-04／AC-05、06 | 歷史回復草稿 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。從 revision 1 回復，經核准發布為 revision 3 |
| WB-04／AC-05、06 | 衝突保留輸入 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。另一人編輯後舊版儲存回 409，讀回保留輸入 |
| WB-04／AC-05、06 | 遺失回應讀回與防重送 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。丟棄成功回應後讀回，只有一筆分配發布 |
| WB-04、05／AC-07 | 跨 Agent 授權投影 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 限域使用者可見 2 筆，撤權回 403 並清除清單。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 排序、分頁及深連結 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 53 筆分為 50 與 3 筆；第二頁鍵盤返回原連結。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 公司分配集合計數 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 分配發布後由 4 增至 5；停用保留分配。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 待審集合計數與清單一致 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 同一筆核准後公司 53 → 52、Workspace 2 → 1。[實機驗收](inbox-verification.md) |
| WB-05／AC-07 | 責任人身分來源及寫入 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 具名平台管理者透過草稿新增，缺編輯權回 403。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 用途、版本及稽核 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 發布 revision 2；稽核列出作者、基準、理由及前後值。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 重新登入讀回 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 390px 登出並重登，Gateway 與頁面讀回相同兩欄，撤權後清除。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 停用影響列舉與實際分配 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 通過。兩個 Project 的同名 Workspace 各一筆，與實際分配一致 |
| WB-05／AC-07 | 空、未知、過期與失敗預檢 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 通過。可辨識空、未知、部分回報、過期和失敗 |
| WB-05／AC-07 | 案例與測試集版本保存 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 儲存及重新讀回相同測試集，過期版本回 409。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 固定兩版並隔離執行 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 兩個案例分別執行發布版及固定草稿版，含工具回合共 8 次模型呼叫。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 授權、冪等與保留期限 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 唯讀者、撤權、重送同一 run ID、到期清除及中斷保留帳務均通過。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 結果比較及缺漏 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 兩個案例改善；手機唯讀可重開同一比較。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 費用與影響估算 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 確認預估前呼叫 0 次。TWD 150,000 micros，JPY 有一筆用量待確認。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 試跑排除正式統計 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 試跑前後同一正式任務的任務數、成功率、等待、費用分組及下鑽一致。[驗收](evaluation-evidence.md) |
| DESIGN.md | 共用色彩、字級、數值與間距 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 側欄、帳戶及作用域 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 表單高度、箭頭、對齊及觸控 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 對齊 44px、原生選單鍵盤、系統箭頭及 Chromium 觸控模擬通過。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | B 桌面分欄與窄版返回 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 1440px 側欄 224px、詳情 360px，390px 獨立詳情返回原列。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | A 趨勢與對等資料表 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 同口徑每日資料表及兩期 16／4 件。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | C 差異及可用動作 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 首屏可讀預檢，核准按鈕下緣 827 CSS px。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 鍵盤、焦點與輪詢 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 1440、1280、390 px | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 三個尺寸主體水平溢出 0px。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 200% 縮放及水平溢出 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | Chromium 原生頁面縮放至 720 CSS px，完成預檢及問題定位。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 一般文字 4.5:1 對比 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | B、A、C 最低對比分別 5.41、5.68、5.41。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 長中文及失敗狀態 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 長中文折行、501、部分資料及失敗重試經瀏覽器檢查。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 三畫面截圖與具名流程錄影 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 兩名合成 OIDC 管理者透過真實 Gateway 操作，三張截圖與 24 秒影片已保存。[視覺與互動證據](visual-acceptance.md) |
