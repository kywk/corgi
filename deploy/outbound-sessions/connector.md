# 隔離網段 Connector

由隔離網段主動透過 HTTPS 連入 Gateway。Connector 不開監聽埠。防火牆只允許它存取核准的 Gateway 和上游，封鎖 Gateway 主動連到隔離網段。兩端需校時，並信任對方服務使用的 TLS 根憑證。代理伺服器只轉送，不重試 POST，禁止記錄授權標頭、世代與本文。

從 [範例](connector.example.json) 建立私人設定。每條路由使用獨立、高熵、至少 32 字元的環境變數權杖。兩端部署相同的 route 與 targets，只有 Connector 需要上游權杖。REST 若有 tenant，在 rest URL 尾端加入該 tenant，Gateway 的 AllowedEndpoints 維持名片原始介面網址。MCP 必須列出核准的上游工具名稱。端點限 HTTPS，不接受查詢字串、片段、重新導向或任意代理。推播只允許固定網址。

## Gateway 接線

Connector 結構始於 V17。部署本版請依[空庫部署指南](../README.md)套用及驗證全部遷移至 V18。以下程式片段放在模組內的宿主，使用 internal/gateway 與 internal/connector/session。spec 是解碼後的 session.Config，cfg 是既有 gateway.Config。所有 Gateway 共用資料庫、加密金鑰與路由設定。

```go
routes, err := gateway.NewConnectors(map[string]gateway.ConnectorConfig{
    spec.Route: {Token: os.Getenv(spec.TokenEnv), Targets: spec.Targets},
})
if err != nil { return err }
remote, err := routes.Client(spec.Route, "card", "http", "rpc")
if err != nil { return err }
if cfg.RemoteConfig == nil { cfg.RemoteConfig = gateway.RemoteConfig{} }
cfg.RemoteConfig[spec.Targets["card"].URL] = gateway.RemoteTarget{
    Client: remote, ConnectionMode: "connector", CredentialRef: "agent",
    AllowedEndpoints: []string{spec.Targets["http"].URL, spec.Targets["rpc"].URL},
    CostPolicyID: "fixed", Pricing: gateway.AgentPricing{Kind: "free"},
}
g, err := gateway.OpenWithAdmin(ctx, cfg, admin)
if err != nil { return err }
defer g.Close()
handler, err := routes.Start(ctx, g)
if err != nil { return err }
defer routes.Stop()
server.Handler = handler
```

在 HTTP 伺服器啟動前完成設定。使用 Start 回傳的外層 handler，讓連線訊框使用獨立大小限制。先關閉 HTTP 伺服器再執行上述 defer。Stop 停用本機路由，其他實例不受影響。

- 推播使用 `routes.Client(spec.Route, "updates")` 並設定 10 秒逾時。宿主在目的地通過授權且 `routes.Ready(ctx, spec.Route)` 為真時才宣告推播能力。在 Gateway 內將專用 client 傳入 `deliverPushWith`，多目的地時依核准網址選用對應 client。
- MCP 使用 `routes.Client(spec.Route, "tools")` 作為 `internal/connector/mcp.Config.HTTPClient`，Endpoint 設為該工具網址，Token 留空。保留既有審核摘要與單次 grant 消耗。
- 任一路由建立失敗或離線都拒絕操作，不以預設 client 代替。以 `routes.Revoke(ctx, spec.Route)` 永久停用該路由，重啟不會復權。輪替權杖或變更目的地時使用新 route ID，停用舊路由並移除舊設定。

## Connector 與訊框

在隔離網段執行 `go run ./cmd/connector "$CONNECTOR_CONFIG"`，以 SIGTERM 關閉。Gateway 及上游只經由部署核准的 HTTPS 連線存取。訊框使用 POST `/v1/connectors/{route}/{action}`、Bearer 與 JSON。

| action | 行為 |
| --- | --- |
| open | 比對 Corgi-Targets 指紋，回 204 與 Corgi-Generation。全新實例取代舊連線，網路重連須附原世代 |
| poll | 附世代並續租 20 秒，無工作回 204，有工作回 200 與 Call。每次只領一筆 |
| heartbeat | 所有並行名額忙碌時也能續租 |
| result | 只接受同世代已領取、未逾期且尚未完成的 Result，成功回 204 |
| close | 終止本世代租約 |

Call 包含 ID、Target、Method、Suffix、Query、Deadline、Header、Body。Result 包含 ID、Status、Header、Body。ID 每次嘗試唯一，Body 以 base64 編碼。單次本文上限 4 MiB，訊框 6 MiB，最長 300 秒。適用有限長度的回應。失敗回報 Status 為 0。認證或目的地不符回 403，世代、租約、回報或授權失效回 409。已領取工作不重派，送達不明交由上層依原 messageId 對帳。資料庫僅保存加密的短期請求或結果，呼叫結束刪除，程序意外終止的過期資料在新連線建立時清除。

## 遠端 Agent 健康檢查

Gateway 只對已核准且符合路由設定的 `rest` 或 `rpc` 原址送出 `HEAD`。網址須完全相符，包含尾端斜線。不得附加路徑、查詢字串或本文。若 tenant 路徑與核准網址不同，Connector 拒絕探測，不改寫網址或改走直連。

健康請求的 Header 只傳 `Corgi-Health-Nonce`（32 個隨機位元組以無填充 Base64URL 編碼）。Connector 設定 `Cache-Control: no-store`，只使用目的地在隔離端設定的認證。健康回應不傳本文，只傳下列三個單值標頭。

- `Corgi-Health-Nonce` 必須原樣回送本次值。
- `Corgi-Health` 可為 `ready`、`busy` 或 `offline`。
- `Corgi-Health-Ttl` 為正整數秒，Gateway 最多採用 30 秒。

Gateway 只採信 HTTP 200 且三個標頭均有效的回應。租約失效、逾時或缺少有效證據時，無法據此判定離線。一般代理操作不傳遞這些健康標頭。

## 獨立服務設定

`GATEWAY_CONNECTORS` 接受上述範例格式的 JSON 陣列，Gateway 只需要每筆的 route、token_env、targets。設定 `GATEWAY_REMOTE_TARGETS` 時在遠端項目加入 `"connector_route":"east"`。Gateway 核對完整 Card URL 和每個 allowed_endpoints 均指向該路由允許的端點，連線上游的權杖由隔離端讀取。推播以核准網址選擇對應的 push 端點，不可配置重複目的地。未啟用 Connector 的直接連線依[遠端註冊](../../contracts/remote-agents.md)設定。

內嵌宿主可設定 `Config.Connectors`，此時由 Open 和 Close 管理啟停，使用 Gateway.Handler() 對外提供服務，不重複呼叫 Start。
