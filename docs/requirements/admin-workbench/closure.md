# 管理工作台逐項驗收

交接基準為 develop 的 `8f9fb9d`。各列記錄交接後驗證，舊環境的結果見 [implementation.md](implementation.md)。

2026-12-01 以 SSH 唯讀核對 lab-masa 執行中的 Compose 服務，映像為 `corgi:lab-8f9fb9df6216`，健康狀態為 healthy。於容器內僅檢查設定是否存在，結果為 `GATEWAY_ADMIN_CONFIG` 未設定、`GATEWAY_ADMIN_TOKEN` 已設定。具名治理的 lab 驗收尚待 OIDC 註冊與具名授權。

| 設計來源 | 驗收項目 | 負責範圍 | 身分、頁面及 Gateway 查核入口 | 實作或檢查入口 | 本輪結果與證據 |
|---|---|---|---|---|---|
| WB-01／AC-01 | 全域平台首頁 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 具名平台管理者進入 A 公司概況。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | Project 與單 Workspace 範圍 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | Project 與 Workspace 具名帳號限域，跨範圍查詢回 404。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | 多重角色及授權深連結 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | 授權矩陣、管理者與值班角色組合及 /corgi/ 深連結通過。[部署驗收](deployment-verification.md)／[快照授權](wb-02-acceptance.md) |
| WB-01／AC-01 | 值班首頁 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 值班任務與撤權通過。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 稽核首頁及匯出權 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 稽核搜尋通過。TestPostgresEnterpriseOIDCScope 與稽核匯出 PostgreSQL 案例驗證無匯出權回 403、跨範圍回 404。[部署驗收](deployment-verification.md) |
| WB-01／AC-01 | 撤權清理 | 部署 | 各角色及 V1；角色首頁、`/v1/admin/session` | console.tsx、main.tsx、enterprise_ea8.py | EA8 值班撤權、收件匣清除、限域任務快照返回 #scope 及生命週期讀權撤回皆通過。[部署驗收](deployment-verification.md) |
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
| WB-02／AC-02、03 | 當前值與任務快照的版本、時間 | 工作台 | 具有效管理 grant；#tasks/{id}/agent-configuration；GET /v1/admin/tasks/{id}/agent-configuration | task_agent_configuration.go、task-agent-configuration.tsx、wb02_snapshot.py | 實際任務保留公司 v1／分配 v3，當前配置為公司 v2／分配 v4；已對帳兩份時間。[WB-02 驗收](wb-02-acceptance.md) |
| WB-02／AC-02、03 | 公司與分配版本及覆寫來源 | 工作台 | 平台或限域 Project 管理者；`#company-agents`、`#projects`；目錄及 Workspace 分配 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 瀏覽器對照已發布分配與公司設定，含委派開關及 Skill 來源。[WB-02 驗收](wb-02-acceptance.md) |
| WB-03／AC-04 | UTC 期間、範圍及觀測時間 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination）；畫面提供 UTC 期間及觀測時間，兩種下鑽沿用相同區間。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 等長前期及零基準 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 本期 16 件、前期 4 件；前期為零呈現無比較基準。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 日趨勢與含零日期 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination）；Gateway 每日分桶與頁面等價資料表一致。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 成功率與零分母 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 真實 Gateway 空集合驗到零完成分母。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 跨 Project 同名 Workspace 去重 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles）；兩個 Project 的 qa 於實機顯示為兩個活躍 Workspace。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 首次等待 P95、缺樣本與排隊 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination）；實機 P95 為 2 秒、9 筆有效樣本及 4 筆缺漏；另驗零有效樣本。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 排行排序及分頁 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 54 個授權 Agent；實機前後頁 50 → 4 → 50，API 位移 0 → 50 → 0，維持相同期間與範圍。[設計補驗](visual-design-checks.md) |
| WB-03／AC-04 | 待處理事項與原因 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 3 筆排隊可下鑽至等待原因；USD 預算達警示值可下鑽至相同 Project 及幣別。[設計補驗](visual-design-checks.md) |
| WB-03／AC-04 | 成本來源、異幣及未知用量 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（cost drilldown matches aggregate）；實機分列 EUR 與 USD，未知用量由 Gateway 保留。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 預算限域 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles）；資料庫限域查詢及 EA8 平台／Workspace 權限均通過。[瀏覽器證據](visual-acceptance.md) |
| WB-03／AC-04 | 任務下鑽及返回 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 瀏覽器核對期間、維度及任務請求；返回還原原連結焦點。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 成本下鑽及返回 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 實際明細與統計對帳，返回還原原連結焦點。[視覺與互動證據](visual-acceptance.md) |
| WB-03／AC-04 | 空集合、403、未支援及查詢失敗 | 概況 | 平台或限域 Project 管理者；`#overview`；`GET /v1/admin/statistics` | overview.tsx、admin_statistics.go | 真實空集合、值班 403；瀏覽器攔截 501 與重新整理失敗檢查重試。[視覺與互動證據](visual-acceptance.md) |
| WB-04／AC-05、06 | 草稿基準及原因 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。公司與分配各從基準 0 開始。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 逐欄差異與作用域 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。核對公司目錄、Project／Workspace 與欄位差異。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 預檢阻擋定位 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。可從阻擋定位欄位差異與政策／模型設定。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 當版核准與作者自審拒絕 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。作者及參與編輯者自審 403，撤權後舊核准不可發布。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 駁回後重新編輯 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。駁回後須儲存新草稿版本再預檢。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 發布者及稽核事件 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。核對具名操作者、範圍、版本及變更原因。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 公司與分配兩個 revision | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。公司 revision 2、分配 revision 1。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 歷史回復草稿 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。從 revision 1 回復，經核准發布為 revision 3。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 衝突保留輸入 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。另一人編輯後舊版儲存回 409，讀回保留輸入。[治理實機紀錄](governance-acceptance.md) |
| WB-04／AC-05、06 | 遺失回應讀回與防重送 | 發布 | 具名平台或 Project 管理者；目錄或分配的 drafts、revisions | releases.tsx、release-api.ts、enterprise_ea8.py | 通過。丟棄成功回應後讀回，只有一筆分配發布。[治理實機紀錄](governance-acceptance.md) |
| WB-04、05／AC-07 | 跨 Agent 授權投影 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 限域使用者可見 2 筆，撤權回 403 並清除清單。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 排序、分頁及深連結 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 53 筆分為 50 與 3 筆；第二頁鍵盤返回原連結。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 公司分配集合計數 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 分配發布後由 4 增至 5；停用保留分配。[實機驗收](inbox-verification.md) |
| WB-04、05／AC-07 | 待審集合計數與清單一致 | 收件匣 | 具備目標 grant 的管理者；`GET /v1/admin/release-inbox` | Gateway 與 Agent 目錄 | 同一筆核准後公司 53 → 52、Workspace 2 → 1。[實機驗收](inbox-verification.md) |
| WB-05／AC-07 | 責任人身分來源及寫入 | 生命週期 | 具名平台管理者；公司 Agent 詳情、目錄 drafts 及 revisions，另驗欄位讀寫權 | agent_lifecycle.go、agent_lifecycle_test.go、enterprise_ea8.py | 具名平台管理者透過草稿新增，缺編輯權回 403。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 用途、版本及稽核 | 生命週期 | 具名平台管理者；公司 Agent 詳情、目錄 drafts 及 revisions，另驗欄位讀寫權 | agent_lifecycle.go、agent_lifecycle_test.go、enterprise_ea8.py | 發布 revision 2；稽核列出作者、基準、理由及前後值。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 重新登入讀回 | 生命週期 | 具名平台管理者；公司 Agent 詳情、目錄 drafts 及 revisions，另驗欄位讀寫權 | agent_lifecycle.go、agent_lifecycle_test.go、enterprise_ea8.py | 390px 登出並重登，Gateway 與頁面讀回相同兩欄，撤權後清除。[生命週期驗收](implementation.md#wb-05-責任人與用途驗收) |
| WB-05／AC-07 | 停用影響列舉與實際分配 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 通過。兩個 Project 的同名 Workspace 各一筆，與實際分配一致。[治理實機紀錄](governance-acceptance.md) |
| WB-05／AC-07 | 空、未知、過期與失敗預檢 | 生命週期 | 具名且具目標授權的管理者；Agent 詳情、草稿和預檢 | agent-lifecycle.tsx、lifecycle-contract.md | 通過。可辨識空、未知、部分回報、過期和失敗。[治理實機紀錄](governance-acceptance.md) |
| WB-05／AC-07 | 案例與測試集版本保存 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 儲存及重新讀回相同測試集，過期版本回 409。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 固定兩版並隔離執行 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 兩個案例分別執行發布版及固定草稿版，含工具回合共 8 次模型呼叫。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 授權、冪等與保留期限 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 唯讀者、撤權、重送同一 run ID、到期清除及中斷保留帳務均通過。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 結果比較及缺漏 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 兩個案例改善；手機唯讀可重開同一比較。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 費用與影響估算 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 確認預估前呼叫 0 次。TWD 150,000 micros，JPY 有一筆用量待確認。[驗收](evaluation-evidence.md) |
| WB-05／AC-07 | 試跑排除正式統計 | 生命週期 | 具名全域平台管理者；公司 Agent 試跑，限域 evaluation/suite、quotes、runs | agent-evaluation.tsx、evaluation_worker.go、evaluation_postgres_test.go | 試跑前後同一正式任務的任務數、成功率、等待、費用分組及下鑽一致。[驗收](evaluation-evidence.md) |
| DESIGN.md | 共用色彩、字級、數值與間距 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 實機量測正文 16／24px，頁名 32px，區塊 20px，主數值 40px。排行、版本、費率與請求上限靠右。[設計補驗](visual-design-checks.md) |
| DESIGN.md | 側欄、帳戶及作用域 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 桌機與窄版鍵盤開啟帳戶，Esc 返回焦點；跨 Project 時清除前一 Workspace。[設計補驗](visual-design-checks.md) |
| DESIGN.md | 表單高度、箭頭、對齊及觸控 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 對齊 44px、原生選單鍵盤、系統箭頭及 Chromium 觸控模擬通過。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | B 桌面分欄與窄版返回 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 1440px 側欄 224px、詳情 360px，390px 獨立詳情返回原列。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | A 趨勢與對等資料表 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 同口徑每日資料表及兩期 16／4 件。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | C 差異及可用動作 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 首屏可讀預檢，核准按鈕下緣 827 CSS px。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 鍵盤、焦點與輪詢 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 實際 session 及任務輪詢後仍保留選列與焦點。Workspace 草稿返回連結另由整合治理腳本驗證。[設計補驗](visual-design-checks.md) |
| DESIGN.md | 1440、1280、390 px | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 三個尺寸主體水平溢出 0px。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 200% 縮放及水平溢出 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | Chromium 原生頁面縮放至 720 CSS px，完成預檢及問題定位。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 一般文字 4.5:1 對比 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | B、A、C 最低對比分別 5.41、5.68、5.41。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 長中文及失敗狀態 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 長中文折行、501、部分資料及失敗重試經瀏覽器檢查。[視覺與互動證據](visual-acceptance.md) |
| DESIGN.md | 三畫面截圖與具名流程錄影 | 設計 QA | 具名管理者；公司概況、公司 Agent 及草稿審閱 | styles.css、workbench_acceptance.py | 兩名合成 OIDC 管理者透過真實 Gateway 操作，整合版三張截圖與流程錄影已保存。[視覺與互動證據](visual-acceptance.md) |

## 最終整合驗收

正式建置使用整合版 `94c9b8e`。下表的身分及資料來自本次專用環境。lab 查核使用執行中容器，結果列於表首。

| 範圍 | 條件及結果 |
| --- | --- |
| 建置及服務 | Admin、Starter 型別檢查與正式建置通過。完整 Go 回歸啟用 PostgreSQL、OIDC、EA7 工作流與試跑瀏覽器測試，234 個測試及子案例通過。另以 `bash integration/run.sh all` 使用專用 Compose 驗證 A2、A4、PT，exit 0 並回收資源。 |
| 從概況到發布 | Chromium 使用兩個具名合成 OIDC 帳號與專用 PostgreSQL，由概況下鑽任務及成本、檢查 Agent、預檢改價、獨立審閱、發布及 Workspace 分配。Gateway 與稽核讀回公司 revision 2、分配 revision 1。三張截圖、流程錄影與量測來自同一次最終版執行。[視覺與互動](visual-acceptance.md) |
| 權限及例外 | 最終 Gateway + Chrome 的 enterprise_ea8、release_inbox、wb02_snapshot、workbench_governance 及 lifecycle 分別通過。涵蓋值班撤權、稽核、跨範圍拒絕、責任人重登、費率快照、同一發布回應遺失、歷史回復及跨頁焦點。舊權杖以 smoke.py 與 company_agents.py 在根路徑驗證。獨立 fixture 以 390px 驗證示範切換。 |
| 試跑 | 實際 Gateway 隔離執行固定兩個版本，透過合成 loopback 模型供應商驗證請求、工具回合、判定及費用。正式任務與費用下鑽對帳一致。供應商未收取真實商業費用。[授權、版本、帳務與執行限制](evaluation-evidence.md) |
| 交付提交 | 具名部署 `927d8df`、收件匣 `3abcaf1`、快照 `b669139`、治理 `3112128`、責任人與用途 `6f9c461`、版本試跑 `2336edd`、視覺互動 `d52bd6a` 與 `5eead5a`。整合修正另含 Gateway 取消請求計數 `7b6818b` 與分配草稿返回焦點 `717e5bf`。 |

### 剩餘部署依賴

身分系統管理者須提供核准的 issuer、client ID、群組與兩名不同管理者，將 client secret 交付部署祕密管道，並註冊 `https://lab-masa.nanshan.com.tw/corgi/v1/admin/session/oidc/callback`。部署負責人須在 lab 套用新版映像與持久設定、綁定核准的 grant 及治理開關，並以實際帳號重走雙人發布。啟用 lab 試跑另需專用 Project、Workspace、模型帳戶、費率及 token 上限。手機驗收使用 Chromium 觸控模擬。[部署說明](../../../deploy/lab-masa/README.md#具名登入與發布治理)
