# 分工任務與交接

總整合者負責凍結介面、合併各批及維護驗收紀錄。每個工作單元使用獨立 worktree，依[批次計畫](implementation.md)合併。下表為預定分工。

| 任務 | 主要修改位置 | 交付與必要驗證 |
| --- | --- | --- |
| T0 契約與 fixture | contracts、contracts/fixtures | 建立四種政策、同名平台／Project 資源、手寫衝突、撤銷競爭、舊節點 fixture。交付 API 與 Worker 欄位、錯誤碼及相容性測試 |
| T1 儲存與治理 | internal/gateway/migrations、平台資源治理處理器 | 政策版本與 Project 選擇儲存，草稿、覆核、發布、影響計數；以 PostgreSQL 驗證原子性與授權 |
| T2 解析與快照 | internal/agentresources、internal/gateway/agent_resources_resolution.go、送件與預覽入口 | 共享解析結果、規則優先序、歷史快照；以相同 fixture 比對預覽、已建立任務與子任務 |
| T3 Gateway 執行 | internal/gateway 的排程、租約、工具、附件與結果出口 | claim 相容性、封鎖與 finish 競爭、可信步驟驗證；不能透過替代入口提交未驗證輸出 |
| T4 受管及外部 Worker | runtime、cmd/node、cmd/worker-mcp、Worker 指南 | 分層指令、載入回報與取消；交付一個支援節點與一個不相容節點的執行證據 |
| T5 管理台 | ui/admin、ui/scripts | 平台政策編輯、Project 選擇、生效預覽與診斷；從平台與 Project 兩種身分驗收主要操作 |
| T6 整合與營運 | integration、docs/guides、此目錄的 acceptance.md | 舊資料升級、受管及外部端對端案例、放量與回退；記錄哪些宿主能力已驗證 |

T0 完成後 T1、T5 可平行。T2 可先用純解析 fixture 開工，再接 T1。T3、T4 依凍結的 Worker 契約平行；Gateway 共用入口由 T3 整合，避免多個工作單元重複修改。每項回報提交、執行的案例、結果與限制；整合者只補跨模組驗證，完整套件於 P5 跑一次。
