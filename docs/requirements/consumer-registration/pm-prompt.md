# 消費端註冊工作包接手提示

複製以下內容給下一位 Agent。若工作已推進，依最新交接紀錄及實際證據接續。

```text
請接手 Corgi 消費端註冊、Agent 配給、Handshake 與 Heartbeat 工作包，使用繁體中文與台灣用語。

先讀 AGENTS.md 和 docs/handoff/consumer-registration.md。執行 git status -sb、git log -1 --oneline 與 git ls-files --others --exclude-standard，確認交接文件及未提交變更都在目前工作樹，保留既有成果。依交接文件指定的順序讀 docs/requirements/consumer-registration/ 下的 kickoff.md、spec.md、architecture.md、plan.md、tasks.md、acceptance.md，再按任務補讀專題文件。

Q1–Q74 已確認。先簡述已交付內容、現行程式與目標差異、尚待定版的工程細節及本批退出條件，然後直接執行首個未放行批次。若仍在 CR0，完成 CR00 契約與 Schema、CR01 三語共用測試資料、CR02 註冊審核中心可操作原型。核對現有 Gateway、三語 SDK、管理台與測試，保留已確認的授權、版本及心跳語意。後臺沿用 A 專案工作台，實測部分核准、拒絕、撤銷、手機版與鍵盤操作。

依專案規範分批交付，不建立舊版相容層或資料遷移。實作與受影響的文件、消費端設定及使用指南、範例和測試同批更新。批次結束更新交接文件，列出實際變更、驗證指令、通過、失敗、略過、待環境驗證及下一批進入條件。未經實測的項目不得標記通過。
```
