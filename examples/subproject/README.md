# 同一把母案 Key 建立與查詢子案

準備一個測試母案，讓 Key 具有 `discover`，由工作區管理員在母案的子專案頁為來源 Access Client 開放建立權。從服務端祕密管理工具注入 `CORGI_API_KEY`。以下指令在儲存庫根目錄執行，請替換站點與母案，選擇尚未使用的外部 ID。執行後會保留一筆子案並占用一個名額。

```sh
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/go/run.sh
bash examples/subproject/java/run.sh
bash examples/subproject/node/run.sh
```

三支程式都以「結帳流程測試」建立、重送、依外部 ID 找回並查詳情。預期各印出同一個正式 ID，狀態維持 `PENDING_CONFIGURATION`。若另用新鍵改名建立會收到 409，關閉建立權後建立會收到 403，原有查詢仍須通過母案和單案驗權。詳見 [Go](go/main.go)、[Java](java/README.md)、[Node.js](node/README.md) 及[整合入口](../../integration/README.md)。
