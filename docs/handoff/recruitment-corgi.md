# Recruitment 宿主接入交接

Flashlight 與 Elite 分開配置 Workspace、Project、消費端及發布別名。平台管理者依[上游指南](../guides/agent-publication.md)完成發布，宿主部署只取得核准的連線資訊、業務契約和消費端憑證。

1. 在外部儲存庫核對派工模組及 Spring Gateway 呼叫端。BFF 驗證登入與應徵資料權限、遮罩敏感欄位後，依[消費端指南](../guides/consumer-integration.md)送件。使用服務身分時，BFF 須自行核對每位使用者的操作、任務與成果歸屬。
2. 依業務操作保存 `messageId`、發布網址與任務關聯。領域 callback 依 attempt 冪等寫入。讀回 A2A Artifact 後，先驗證結構與資料修訂再顯示。
3. 兩個產品各自執行宿主冒煙測試。互換憑證及登入者須遭拒，更換相容上游時沿用原網址與請求。宿主程式、站點部署及實際個資權限仍待該儲存庫驗證。
