# Whippet 宿主接入交接

此處列出外部儲存庫待驗工作。接手時先在 Whippet 核對派工、路由、callback 與報告模組的現行入口。

1. 分別為撰稿、瀏覽器驗證等能力取得[發布別名、契約與消費端授權](../guides/agent-publication.md)。平台初始化與宿主執行憑證分開。
2. 產品後端依[HTTP+JSON 指南](../guides/consumer-integration.md)送件。保存 Workspace、Project、登入者、操作修訂、發布網址、`messageId`、`contextId`、`taskId` 與報告關聯。重連先查原任務，取消須等確認。
3. 確認使用者仍可讀取該報告後才採用通過驗證的 Artifact。保留產品核准流程，領域 callback 另驗呼叫者及 attempt 冪等性。
4. 在宿主隔離環境驗證回應遺失、跨登入者拒絕、撤權、晚到結果與更換相容成員。交付宿主版本、重跑指令與去識別化證據。
