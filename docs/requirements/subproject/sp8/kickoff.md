# SP8 開工入口

**先查[實測紀錄](acceptance.md)與私人交接，再從首個未通過項目接續。** 目標為 Corgi、CP 前後端、惠比特與本機兩台 Manager 的整合驗證。已有正式子案時沿原工作區與建立鍵查回。

1. 讀根目錄 AGENTS.md、[SP7 影響盤點](../sp7-consumer-impact.md)、[SP8 規格與決策](spec.md)及[架構圖](architecture.md)。先確認兩個 Workspace 的語意及下游差異。
2. 按[介面](interfaces.md)、[分批計畫](plan.md)、[檔案所有權](tasks.md)領取工作。先讀各庫規範、目前分支及未提交變更。
3. 實機操作先讀本機 local/AGENTS.md、指定環境入口及該入口的 SP8 私人 prompt。公開文件不含主機、真實部署設定或憑證。沒有私人入口時可做靜態盤點，不猜測目標。
4. 用[驗收矩陣](acceptance.md)和[驗證與復原](verification.md)保存本批證據。交接後續 Agent 可直接使用下方[通用指令](pm-prompt.md)。

SP7 歷史指令只供追溯，不繼承該批的 Git 推送、舊庫重建或清理操作。SP8 的設計授權涵蓋必要下游修正及管理端配置。勿改動無關工作樹或既有業務資料。
