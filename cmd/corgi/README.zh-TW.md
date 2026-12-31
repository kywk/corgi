# Corgi 消費端 CLI

[English](README.md) | 繁體中文

在根目錄執行 `go build -o ./corgi ./cmd/corgi`。由環境注入受信任的 HTTPS Gateway 位址 `CORGI_ENDPOINT`（保留部署前綴，省略 /v1）與 Workspace API Key `CORGI_API_KEY`。成功輸出 JSON，失敗寫入標準錯誤並以非零狀態結束。

```sh
./corgi discover list demo
./corgi discover get demo summary
./corgi subproject list demo
./corgi subproject create demo ext-1 範例 request-1
./corgi subproject archive demo prj_child 3 結案
printf '%s' '{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"整理筆記"}]}}' > request.json
./corgi a2a send demo summary request.json
./corgi a2a get demo summary task-id
./corgi a2a cancel demo summary task-id
./corgi verify-receipt task-id receipt.json output.bin
```

兩個 list 可在專案 ID 或 Slug 後加 nextCursor。建立子案時最後一項是 Idempotency-Key，重送同一請求請沿用。永久封存需指定子案 ID、目前版本與原因，409 時重新查詢。

A2A 會先探索別名，再由 [Go SDK](../../sdks/go/README.zh-TW.md) 檢查名片網址並呼叫 HTTP+JSON 介面，不另驗名片簽章。驗證回條時從 Task 或 Artifact 的 metadata 取出 `https://corgi.internal/ext/receipt/v1` 對應的 JSON 物件，保留 jws。CLI 向 Gateway 取得 JWKS，核對指定任務及原始輸出位元組（含換行）。
