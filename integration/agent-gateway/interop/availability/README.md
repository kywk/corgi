# CR4 三語 SDK 心跳 HTTP 驗收

在儲存庫根目錄執行既有入口。預設略過，單跑一語可改用 `-run TestPA41/java`。

```sh
CORGI_PA41=1 env -u GOROOT go test -race -count=1 -v -run TestPA41 ./integration/agent-gateway/interop
```

需要根模組指定的 Go、JDK 17 以上、Maven、Node.js 20 以上及 npm。Node.js 使用 sdks/node/node_modules 或 npm 離線快取，缺少相依套件時先在 sdks/node 執行 npm ci。每語從工作樹建置 SDK，在暫存目錄啟動獨立程序，只使用測試產生的回環 HTTP 服務與合成憑證。無須資料庫、實機設定或外部測試資料。

每語用一個 Client 連兩個 Project。選用 background 設定，透過主動 refresh 推進[心跳](../../../../docs/requirements/consumer-registration/heartbeat.md)，避免依賴計時器抖動。每語建置與執行合計上限 3 分鐘，探針上限 20 秒。

- A 探索握手後以正式 ID 做四次 GET。首次回報忙碌但在線且可送件，第二次以 ETag 取得 304 並保留狀態。第三次撤銷 review 第 7 版，確認 SDK 在本機拒絕送件。第四次核准第 8 版並以新版送件。
- B 僅有 invoke 權限，使用 [Manifest](manifest.json) 與 verify-only 握手。四項需求中三項可用，report 待審。一次 POST availability/query 保留需求順序、摘要與指定配給，核准後直接可用。A 撤銷期間，B 同名 review 仍以第 7 版送件。
- 驗證兩次獨立握手、心跳觀測標頭、條件請求與兩次原生送件。未預期的註冊、額外送件或跨專案請求會失敗。

此入口驗證 SDK 對 HTTP 回應的行為。排程與證據到期邊界由 SDK 時鐘測試涵蓋，實際授權、持久化與派工另見[真實 Gateway 驗收](../../../sdk_availability/README.md)。
