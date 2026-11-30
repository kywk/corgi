# 管理工作台逐項驗收

交接基準為 develop 的 `8f9fb9d`。各列記錄交接後驗證，舊環境的結果見 [implementation.md](implementation.md)。

2026-12-01 以 SSH 唯讀核對 lab-masa 執行中的 Compose 服務，映像為 `corgi:lab-8f9fb9df6216`，健康狀態為 healthy。於容器內僅檢查設定是否存在，結果為 `GATEWAY_ADMIN_CONFIG` 未設定、`GATEWAY_ADMIN_TOKEN` 已設定。具名治理的 lab 驗收尚待 OIDC 註冊與具名授權。

| 設計來源 | 驗收項目 | 負責範圍 | 實作或檢查入口 | 本輪結果與證據 |
|---|---|---|---|---|
| WB-01／AC-01 | 全域平台首頁 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | Project 與單 Workspace 範圍 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 多重角色及授權深連結 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 值班首頁 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 稽核首頁及匯出權 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 撤權清理 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 既有 V1 權杖 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | OIDC 回呼與兩名具名管理者 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-01／AC-01 | 重建 service.env 保留設定 | 部署 | console.tsx、main.tsx、enterprise_ea8.py | 待驗 |
| WB-02／AC-02、03 | 目錄搜尋排序與捲動 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 選取詳情與鍵盤返回 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 空目錄建立草稿 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 身分識別、能力與啟用 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 模型路由、模型及上限 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 工具、Harness 與指示 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | Skill 繼承、零項及子集 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 關閉委派前提示 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 費率及幣別最小單位 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 當前值與任務快照的版本、時間 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-02／AC-02、03 | 公司與分配版本及覆寫來源 | 工作台 | agent-inspector.tsx、agent-workbench.tsx、assignment-form.tsx | 待驗 |
| WB-03／AC-04 | UTC 期間、範圍及觀測時間 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 等長前期及零基準 | 概況 | overview.tsx、admin_statistics.go | 待驗 |
| WB-03／AC-04 | 日趨勢與含零日期 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 成功率與零分母 | 概況 | overview.tsx、admin_statistics.go | 待驗 |
| WB-03／AC-04 | 跨 Project 同名 Workspace 去重 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles），瀏覽器操作待驗 |
| WB-03／AC-04 | 首次等待 P95、缺樣本與排隊 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 排行排序及分頁 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（filters, availability and pagination），瀏覽器操作待驗 |
| WB-03／AC-04 | 待處理事項與原因 | 概況 | overview.tsx、admin_statistics.go | 待驗 |
| WB-03／AC-04 | 成本來源、異幣及未知用量 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（cost drilldown matches aggregate），瀏覽器操作待驗 |
| WB-03／AC-04 | 預算限域 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles），瀏覽器操作待驗 |
| WB-03／AC-04 | 任務下鑽及返回 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（scope and roles），瀏覽器操作待驗 |
| WB-03／AC-04 | 成本下鑽及返回 | 概況 | overview.tsx、admin_statistics.go | PostgreSQL 16 已通過 TestPostgresAdminStatistics（cost drilldown matches aggregate），瀏覽器操作待驗 |
| WB-03／AC-04 | 空集合、403、未支援及查詢失敗 | 概況 | overview.tsx、admin_statistics.go | 待驗 |
| WB-04／AC-05、06 | 草稿基準及原因 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 逐欄差異與作用域 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 預檢阻擋定位 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 當版核准與作者自審拒絕 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 駁回後重新編輯 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 發布者及稽核事件 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 公司與分配兩個 revision | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 歷史回復草稿 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 衝突保留輸入 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04／AC-05、06 | 遺失回應讀回與防重送 | 發布 | releases.tsx、release-api.ts、enterprise_ea8.py | 待驗 |
| WB-04、05／AC-07 | 跨 Agent 授權投影 | 收件匣 | Gateway 與 Agent 目錄 | 待驗 |
| WB-04、05／AC-07 | 排序、分頁及深連結 | 收件匣 | Gateway 與 Agent 目錄 | 待驗 |
| WB-04、05／AC-07 | 公司分配集合計數 | 收件匣 | Gateway 與 Agent 目錄 | 待驗 |
| WB-04、05／AC-07 | 待審集合計數與清單一致 | 收件匣 | Gateway 與 Agent 目錄 | 待驗 |
| WB-05／AC-07 | 責任人身分來源及寫入 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 用途、版本及稽核 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 重新登入讀回 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 停用影響列舉與實際分配 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 空、未知、過期與失敗預檢 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 案例與測試集版本保存 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 固定兩版並隔離執行 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 授權、冪等與保留期限 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 結果比較及缺漏 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 費用與影響估算 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| WB-05／AC-07 | 試跑排除正式統計 | 生命週期 | agent-lifecycle.tsx、lifecycle-contract.md | 待驗 |
| DESIGN.md | 共用色彩、字級、數值與間距 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 側欄、帳戶及作用域 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 表單高度、箭頭、對齊及觸控 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | B 桌面分欄與窄版返回 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | A 趨勢與對等資料表 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | C 差異及可用動作 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 鍵盤、焦點與輪詢 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 1440、1280、390 px | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 200% 縮放及水平溢出 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 一般文字 4.5:1 對比 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 長中文及失敗狀態 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
| DESIGN.md | 三畫面截圖與具名流程錄影 | 設計 QA | styles.css、workbench_acceptance.py | 待驗 |
