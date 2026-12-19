# 以三語薄層 SDK 呼叫 A2A v1.0

依[串接指南](../../docs/guides/consumer-integration.md)設定 CORGI_URL、CORGI_TOKEN、CORGI_PROJECT 與 CORGI_ALIAS。選擇已核准、啟用且接受文字的測試目標。每次執行都會以 REST 探索該 alias，然後送出一筆新的 message:send，印出 JSON 結果。範例信任指定的 Gateway，未另外下載及驗證 Card 或回條簽章。

從本目錄選一種執行。Go 模組使用工作樹內的 SDK，Node.js 直接匯入同一份原始碼庫中的 ESM。

```sh
# Go 1.23+
go build -o /tmp/consumer-a2a .
go run .

# Node.js 20+
node main.mjs

# JDK 17+、Maven，以下使用 POSIX classpath
mvn -q -f ../../sdks/java/pom.xml compile dependency:build-classpath -Dmdep.outputFile=target/classpath.txt
java -cp "../../sdks/java/target/classes:$(cat ../../sdks/java/target/classpath.txt)" Main.java
```

若回傳 task，請以 task.id 呼叫同一個 Agent 的 GetTask。範例只展示送件，未自動等待完成。
