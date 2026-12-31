# 以三語薄層 SDK 呼叫 A2A v1.0

[English](README.md) | 繁體中文

依[串接指南](../../docs/guides/consumer-integration.md)設定 CORGI_URL、CORGI_TOKEN、CORGI_PROJECT 與 CORGI_ALIAS。選擇已核准、啟用且接受 JSON 物件的測試目標。先以 REST 探索該 alias。預設送出一筆新的 message:send，印出結果。範例信任指定的 Gateway，未驗證 Card 或回條簽章。正式串接時請依[驗證名片與成果](../../docs/guides/consumer-integration.md#驗證名片與成果)啟用。

設定 CORGI_RECOVER_MESSAGE_ID 為先前送件保存的 messageId 時，三個範例都切換到[唯讀查件](../../contracts/a2a.md#按訊息鍵查件)。找到時印出任務摘要，null 表示結果未明。能力不足、空鍵或傳輸錯誤會結束程式，絕不改送新任務。移除此變數才會建立新操作。

新操作使用新的 messageId 和單一 data Part。服務整合時請先持久保存操作鍵，並遵循[重送限制](../../docs/guides/consumer-integration.md#首次送件與重送)。

本地任務已受理但回應遺失時，請執行查件範例。專案額滿仍可找回原任務。重播仍檢查授權與速率，遇到 429 請遵守 `Retry-After`。

```json
{"parts":[{"data":{"text":"整理筆記"}}]}
```

從本目錄選一種執行。請先將 TMPDIR 指向已建立的測試目錄。Go 模組使用工作樹內的 SDK，Node.js 直接匯入同一份原始碼庫中的 ESM。

```sh
# Go 1.26+
go build -o "$TMPDIR/consumer-a2a" .
go run .

# Node.js 20+
node main.mjs

# JDK 17+、Maven，以下使用 POSIX classpath
mvn -q -f ../../sdks/java/pom.xml compile dependency:build-classpath -Dmdep.outputFile=target/classpath.txt
java -cp "../../sdks/java/target/classes:$(cat ../../sdks/java/target/classpath.txt)" Main.java
```

若回傳 task，請以 task.id 呼叫同一個 Agent 的 GetTask。範例只展示送件，未自動等待完成。改用 SSE 時參考[StreamMessage 與 HTTP 逾時選項](../../docs/guides/consumer-integration.md#三語-sdk-串流)。完成後以 `GetTaskRaw`（Java、Node.js 為 `getTaskRaw`）保留原始 data，供[離線驗簽](../../contracts/a2a.md#離線驗證執行回條)。

三語範例在查回模式可額外核對停止證據。設定 CORGI_RECOVER_MESSAGE_ID 及原任務的 CORGI_STOP_TASK、CORGI_STOP_ATTEMPT、CORGI_STOP_AGENT，再執行原範例。缺證或識別不符時以失敗結束，保留待確認，禁止重送。

受管 Outbound 可先在查回模式讀取 `metadata["https://corgi.internal/ext/claim/v1"]`，核對站點及任務後保存 taskId、attemptId、agentId，依序作為上述三個停止參數。不得從待驗 stop/v1 複製識別碼。缺領件或有多代次時保留待查。
