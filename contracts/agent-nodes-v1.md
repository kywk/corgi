# 受管節點 HTTP 契約

[OpenAPI 3.1](openapi-v1.json) 定義 claim 和 finish。以下路徑相對於 `/v1/nodes/{nodeId}`，一律用 POST、`Authorization: Bearer <node_token>`。有本文時使用 `Content-Type: application/json`。Gateway 以節點憑證解析 Workspace，並比對路徑中的 nodeId。

## 節點設定 v1

[節點範本](../examples/managed-node/README.md)中的 snake_case 是程序設定。HTTP 欄位使用 camelCase。每個程序使用獨立的節點身分與憑證，僅向可信的 Gateway 傳送。

## Gateway 配置與報到

先配置節點資格，再呼叫 `/register`，之後每 10 秒送 `/heartbeat`。[控制面](../internal/controlplane/node.go)的兩個操作都更新節點存活狀態，回傳下列欄位。心跳不延長已領取的執行租約。

```json
{"nodeId":"worker-1","heartbeatIntervalSeconds":10,"leaseTtlSeconds":30}
```

## 領取任務

`POST /v1/nodes/{nodeId}/claim` 省略本文或傳 `{}` 時預設租約 180 秒。可傳 `{"leaseSeconds":300}` 指定 1–600 秒的整數，超出範圍回 400。無可領任務時回 204，沒有本文。成功回 200，見[完整回應](../examples/managed-node/README.md#領取任務)。

- `assignment.workspaceId`、`nodeId` 識別節點，`projectId`、`taskId` 識別任務。子案沿用母案發布時，排程依發布來源核對節點資格，執行仍屬子案。
- `targetAlias` 是任務的發布別名。`input` 是最新一筆使用者輸入的 JSON 值。A2A 送入單一 `parts[0].data` 時，直接讀取該值，補件後以最新輸入為準。
- 保存 `attemptId` 與 `version`，在 `leaseExpiresAt` 前完成。任務也可能提前取消或逾時。

## 受管模型呼叫

`POST /attempts/{attemptId}/model` 以 `request` 包裝聊天請求。[Gateway](../cmd/corgi-gateway/model.go)檢查執行中的任務與預留額度，依授權路由指定模型，固定 `stream=false`、`n=1`。

### 受管模型帳務與路由嘗試

Gateway 取租約與額度預留兩者較早的到期時間作為呼叫期限。現行模型處理器只接受上述 model 操作，節點不另行呼叫 reserve、start 或 settle。

## 完成執行

`POST /v1/nodes/{nodeId}/attempts/{attemptId}/finish` 使用領件時的版本，將 JSON 結果直接放入 `output`。

```json
{"version":2,"status":"completed","output":{"summary":"ok","count":2}}
```

回 200 時讀取 `taskId`、新 `version`、`status` 與 `receipt`。只有 `completed` 簽發[執行回條](a2a.md#離線驗證執行回條)。`input-required`、`failed`、`canceled`、`rejected` 的 output 作為 Agent 訊息，receipt 為 null。版本不符、執行已結束或租約過期時回 409，停止以該版本提交。
