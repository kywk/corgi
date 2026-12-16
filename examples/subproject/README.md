# 同一把母案 Key 建立、查詢與執行子案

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

## 同 Key 雙案執行

從根目錄依[整合入口](../../integration/README.md)準備隔離 PostgreSQL 與三語工具，再執行

```sh
CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLiveSDK$/^SP2$'
```

母案需已核准 writer 與 reviewer，Key 另需 `invoke`。保留兩個名額，外部 ID 最長 126 個字元，第二案加上 `-B`。測試為每種語言注入 `CORGI_SP2_LIVE=1`，並以標準輸入控制範例。看到 `SP2_CREATED` 後，測試以管理身分逐案配置 writer，核准啟用後送入 `ENABLED`。兩案都應為部分可用。程式在本機拒絕 reviewer，分別呼叫 writer，印出 `SP2_SENT` 與兩個不同的任務 ID。測試核對派工、預留、收據及心跳後送入 `CLOSE`，收到 `SP2_CLOSED` 後再觀察 12 秒，最後送入 `EXIT`。一般建立範例不需設定此旗標。
