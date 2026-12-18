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

## SP75 從母案註冊到子案執行

從[隔離測試入口](../../integration/README.md#子案執行面-sp75ac24)重跑。註冊案例用 accounting 母案與 [first.json](../../integration/testdata/consumer-registration/first.json)，子案案例用 testing 母案與 writer、reviewer 兩項已核准需求。以下步驟可套用到自己的測試專案。

### 1. 核發測試 Key 並核准母案需求

管理員在測試 Workspace 設定 Access Client 的母案授權上限，核發 non_prod Key 時給相同範圍。以下為測試用 grants，請替換正式母案 ID。萬用目標只供隔離驗收。正式服務按用途縮限，Key 僅存服務端。

```json
[{"projectId":"<parent-id>","enabled":true,"targets":["*"],
  "actions":["discover","invoke","read","resume","cancel","requestAgent","registerSkill"]}]
```

1. 以母案握手，提交需求與單正文 Skill 到 `POST /v1/projects/{parent}/registrations`，保留 201 的 registrationId。建立子案另需管理員為此 Access Client 開放母案建立權。子案不接受註冊。
2. 具名審核者在母案註冊中心指派命名空間與提交者，將相依 Skill 與 Agent 需求一起送審。範例選 erp.read、erp.check 和 invoice-reader。先發布可滿足需求的 Agent，再預覽候選，僅選無缺件者。
3. 用候選版本和 policyRevision 試跑，取得 passed 與 evidenceId。重新核對各項 revision，帶證據執行 approve_and_enable。確認 bindings 已出現。預覽和發布本身都不會授權。

### 2. 配給子案並確認可用

以本文開頭的程式建立子案，保留正式 ID。以下對照 [prepare、configure、enable](../../integration/subproject_execution_fixture_test.go)。

1. 新案為 PENDING_CONFIGURATION。管理員在子案設定資源池、能力、模型、併發與預算，授予當地 Agent，確認供應商、節點與 Skill 適用範圍。節點須對該子案報到。
2. 在子案建立發布草稿，固定公司 Agent 與當地配置版本，預檢、覆核並發布。記下各自的 publicationId、publicationRevision。即使母子案別名相同，也要取子案版本。
3. 讀取子案最新 revision，向 `/v1/admin/workspaces/{workspace}/subproject-bindings/preview` POST 下列內容。確認預覽相符後，把回傳的 previewHash 加進原物件，POST 到同一目錄的 `apply`。保留 auditId。若版本衝突，重讀並重新確認。

```json
{"projectId":"<child-id>","revision":1,"bindings":[
  {"name":"writer","publicationId":"<child-publication-id>","publicationRevision":1,"enabled":true}
]}
```

4. 用母案 Key 查 `GET /v1/projects/{parent}/subprojects/{child-id}`。writer 可用時為 PARTIALLY_AVAILABLE（1/2）。對 reviewer 取新版本重做步驟 3，兩項都可用才是 AVAILABLE。缺配給回 409 agent_not_configured，停止送件。若已啟用卻回 runtime_unavailable，檢查節點、模型及套件就緒狀態。

### 3. 讓真實 Worker 載入當地套件

[Worker 案例](../../integration/sp75_test.go)只啟用 writer。平台作者建立 writing Skill，包含文字指示、入口 SKILL.md 及 references/style.md，逐檔上傳，再由另一位管理員覆核發布。平台政策預設 blocked，僅為指定 Workspace、子案和 local-writer 設 required，固定資源 revision，預檢與覆核後發布政策，再發布子案 Agent。此例 Agent 無工具。政策省略 tool_allowlist，空陣列會要求此外部宿主未提供的 gateway_tools_only 能力。

依[套件部署指南](../../docs/guides/agent-resources.md#套件型-skill)安裝原檔與 .corgi-package.json，設定 package_installations、子案專用節點與 layered_load 核准。宿主報到宣告 package_hosts，領件後從 package_entrypoints 讀檔。核對子案、資源版本、套件摘要、正文和逐檔 SHA-256，全部吻合後才回報 resources_loaded。測試宿主以參考檔文字作為結果，不需外部推論。

消費端另以 `GET /v1/projects/{child-id}/requirements/{name}/tasks/{taskId}/resources` 比對 skills 的 name、version、manifestSha256、files 和 loaded。缺證或摘要不符時停止採用結果。載入證據與執行回條分開查核，請勿在任務內放入機密。

### 4. 判讀同步回應與預算拒絕

非串流 Invoke 回傳當下快照。以下是同一訊息初次送件及完成後重播的原生回應節錄。重播須保留相同 messageId、輸入與配給，正常查進度請用需求名和 taskId 查詢。具讀權且能取回單一文字或資料 part 時才可能有 output。檔案或多段結果請走支援 artifact 的傳輸。

```json
{"taskId":"task-example","contextId":"context-example","status":"queued"}
```

```json
{"taskId":"task-example","contextId":"context-example","status":"completed","output":{"summary":"Use short sentences.\n"}}
```

| 原生 status | A2A status.state |
| --- | --- |
| queued | TASK_STATE_SUBMITTED |
| working、cancelling | TASK_STATE_WORKING |
| input_required | TASK_STATE_INPUT_REQUIRED |
| auth_required | TASK_STATE_AUTH_REQUIRED |
| completed | TASK_STATE_COMPLETED |
| failed | TASK_STATE_FAILED |
| canceled | TASK_STATE_CANCELED |
| rejected | TASK_STATE_REJECTED |

以下片段假設已有子案控制代碼 child 和為此業務請求保存的 messageId。任一終態都停止輪詢。只有 completed 才進入結果查核。input_required 和 auth_required 須處理對應互動。

```go
task, err := child.Invoke(ctx, "writer", corgi.SendMessageRequest{Message: corgi.Message{
    MessageID: messageId, Parts: []corgi.Part{corgi.NewDataPart(map[string]string{"note_id": "welcome"})},
}})
if err != nil { return err }
fmt.Println(task.ID, task.Status.State)
```

```java
var req = SendMessageRequest.ofData(Map.of("note_id", "welcome"));
var task = child.invoke("writer", req.withMessage(req.getMessage().withMessageId(messageId))).getTask();
System.out.println(task.getId() + " " + task.getState());
```

```js
const { task } = await child.invoke("writer", { messageId, input: { note_id: "welcome" } });
console.log(task.taskId, task.status);
```

原生拒絕讀取 error.code、message、retryable、actionRequired 與 traceId。409 task_budget_exhausted 由 consumer 核對額度與預留，403 task_price_unavailable 由 admin 檢查價格和幣別。兩者 retryable 均為 false，保留 traceId，請勿自動重送。A2A 兩者均為 403，依 reason 判斷。
