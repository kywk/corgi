# 同一把母案 Key 建立、查詢與執行子案

請先核對[部署版本與 SDK](../../docs/guides/subproject-consumer.md)。下列範例從原始碼建置，另一個專案請依指南安裝套件。若只驗一種語言，選對應的一行執行即可。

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

## 同工作區的治理範例（SP3）

在已設定隔離測試庫的專案根目錄執行下列指令。測試會產生兩個待配置子案、測試節點與具名管理員，分別執行 [Go](go/README.md)、[Java](java/README.md) 和 [Node.js](node/README.md)。

```sh
CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectLiveGovernance$'
```

範例的 `CORGI_SP3_LIVE=1` 分支先批查重複及不可見項，再以獨立管理用戶端查詢建立者授權、開放更名及封存。消費端更名後，管理端預覽並確認兩案的 writer 配給與啟用。最後消費端封存第一案並重查，成功印出 `SP3_OK` 與兩個正式 ID。批查不新增心跳。管理會話與消費端 Key 只在隔離測試程序同時提供，正式服務請分開保管。

單案或批次每列省略 `accessClient` 時，配置對象為建立者。選擇別的來源須先建立獨立授權，再對其共同需求另行預覽及確認。不要把建立者的配給 ID 交給另一個來源。部分成功時，只為失敗列重新取得版本及預覽。

## 跨工作區沿用原連線（SP4）

在[整合測試環境](../../integration/README.md)執行下列指令。測試依序啟動 Go、Java、Node.js 範例，設定 CORGI_SP4_LIVE=1 並協調各階段。管理員在獨立流程執行移轉與重配。

```sh
CORGI_TEST_LIVE_SDK=1 go test -v -count=1 ./integration -run '^TestSubprojectLiveTransfer$'
```

服務使用原母案 Key、母案與外部 ID。Gateway 驗證來源身分並依持有期間解析執行身分。待決期間由 A 管理。B 接受後可查狀態，舊配給送件回 409 agent_not_configured。B 核准並啟用後以原連線呼叫，移回 A 時再次等待當地啟用。不得自動重送業務請求。

以原任務 ID 取得歷史結果，保留原持有期間的費用。撤權或明拒後停止查詢與下載。清單與批查不開心跳，使用完畢釋放最後一個參照。詳見[消費端指南](../../docs/guides/consumer-integration.md)。

## 單一服務從建立到撤權（SP51）

先按[整合入口](../../integration/README.md)執行隔離回歸。測試控制端會設定各語的旗標、Key 和外部 ID，並檢查兩筆收據及重送結果。無須向範例提供管理憑證。

手動驗證時，每語準備不同的全新外部 ID。原母案 Key 需有 discover、invoke、read，母案已核准 writer、reviewer，兩端的 writer 都能接收 `{"note_id":"welcome"}`。只開啟 `CORGI_SP5_LIVE=1`，管理員使用獨立具名會話。互動指令見 [Go](go/README.md)、[Java](java/README.md)、[Node.js](node/README.md)。

**這個流程會送出兩筆任務、永久封存子案，並明拒來源身分。** 只使用專供驗收的資料。每次收到任務 ID，須先確認實際執行、附件與收據，再移轉或封存。請保留原程序及原 Key，移轉後不可重送前一筆業務請求。最後的 `SP5_OK` 只代表消費端檢查通過。實際執行次數與扣款仍需依任務及稽核紀錄核對。

## 母子共用任務預算（SP6）

先在[隔離環境](../../integration/README.md)執行 `go test -count=1 -v ./integration -run '^TestSP6AC18'`。在工作台選擇 Workspace，進入「成本與預算」的「任務成功費預算」。選擇母案共用池，輸入正式母案 ID，以每日 TWD 設硬上限 10,000。同區三個子案分別設 3,000、5,000、5,000。以同一母案 Key 執行範例，保留任務 ID。若已有 8,000 結算及 1,000 預留，兩件各 1,000 的並行送件只有一件能通過。重送已接受的同一訊息不再占用額度。

不要將管理憑證存入消費端。以獨立管理會話查詢母案池及當地子案，依[指南](../../docs/guides/consumer-integration.md#任務成功費達上限時sp6)處理拒絕。切換到 shadow 仍顯示警示，超限不阻擋送件。移轉後在目標 Workspace 另外設定當地限額，來源保留自己的歷史區間。
