# 為兩個租戶建立子專案並驗證 A2A 隔離

[English](README.md) | 繁體中文

使用 Node.js 20+。依[新專案指南](../../docs/guides/new-project.md)授予 Access Client 建立權。設定[共用變數](../../docs/guides/consumer-integration.md)，CORGI_PROJECT 使用母專案正式 ID。請確認母專案至少還能建立兩個子案（預設上限為 100 個未封存子案）。以下命令在本目錄執行。

```sh
node main.mjs create tenant-a tenant-b
```

程式以兩個不同 externalProjectId 呼叫 POST subprojects，每個租戶使用固定 Idempotency-Key，印出正式子專案 ID。重送相同建立請求可沿用原鍵。兩個子專案會保留，請用測試專案執行。

在母案核准並啟用接受 JSON 物件 `{"text":"tenant-a"}` 的 Agent，將 CORGI_ALIAS 設成該別名。沿用建立時的 API Key 即可驗證兩案，無須分別授權或發布。受管目標沿用母案節點資格，領件時的 `assignment.projectId` 仍須是對應子案 ID。其他 Key 不會隨建立操作取得子案授權。

```sh
node main.mjs verify tenant-a tenant-b
```

程式查回兩案、核對 Card 路徑並各送一筆任務。先確認原案可讀，再用另一案查詢相同 taskId。雙向均須回 403 或 404，才會看到兩次 cross-project read denied。驗證失敗時以非零狀態結束。此案例測試同一憑證下的專案隔離，跨 Workspace 權限需另驗。
