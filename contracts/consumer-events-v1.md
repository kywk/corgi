# 事件通知 v1

[English](../docs/en/contracts/consumer-events-v1.md) | 繁體中文

Corgi 以 Webhook 通知專案內的狀態變更。管理操作與欄位定義見 [OpenAPI](openapi-v1.json) 的 event-subscriptions。A2A 推播設定使用相同的投遞與簽章機制，但只收到指定任務的事件。

## 信封

以 JSON POST 投遞，時間為 UTC RFC 3339。同一事件的重試與重送沿用原本的 `id` 與內容。

```json
{
  "id": "evt1",
  "type": "publication.changed",
  "version": 1,
  "occurredAt": "2026-12-23T00:00:00Z",
  "workspaceId": "reports",
  "projectId": "prj_1",
  "subject": {"alias": "summary"},
  "data": {"revision": 3, "enabled": true}
}
```

接收端依 `type` 與 `version` 解讀 `subject` 和 `data`，並忽略不認得的欄位。日後可能新增事件類型，只會送給有訂閱的接收端。內容只含識別碼與狀態，不含任務輸入、成果或憑證。

## 事件目錄

| 類型 | 觸發 | `subject` | `data` |
| --- | --- | --- | --- |
| `task.updated` | 任務狀態改變 | `taskId`、`topic` | `status`，值與 A2A 狀態相同 |
| `publication.changed` | 發布目標經覆核後上線、換版或停用 | `alias` | `revision`、`enabled` |

`topic` 供 A2A 推播內部比對，接收端不需要使用。

## 訂閱與投遞管理

| 方法與路徑 | 說明 |
| --- | --- |
| `PUT /v1/admin/event-subscriptions/{id}` | 送出 `workspaceId`、`projectId`、`url`、`eventTypes`、`enabled`。首次建立時回傳一次性 `secret` |
| `GET /v1/admin/event-subscriptions` | 列出有權管理的訂閱 |
| `POST /v1/admin/event-subscriptions/{id}/rotate-secret` | 回傳新的一次性 `secret` |
| `GET /v1/admin/event-subscriptions/{id}/deliveries` | 最近 200 筆投遞，由新到舊 |
| `POST /v1/admin/event-deliveries/{id}/redeliver` | 重新排入投遞 |

每筆訂閱屬於一個專案。訂閱網址必須是 HTTPS，不能指向內部網路。輪替金鑰、查詢與重送只用 ID 指定對象，訂閱 ID 在多個專案重複時回 409。

投遞的 `status` 為 `pending`、`delivered` 或 `dead`。`lastStatus` 是最近一次收到的 HTTP 狀態，尚未收到回應時為 `null`。

## 簽章與驗證

| 標頭 | 值 |
| --- | --- |
| `X-Gateway-Event-ID` | 信封的 `id` |
| `X-Gateway-Event-Timestamp` | 當次送出的 Unix 秒，十進位整數 |
| `X-Gateway-Signature` | `v1=` 接 64 字元的小寫十六進位 HMAC-SHA256 |

簽章輸入為時間戳的原始標頭字串、單一 ASCII 句點與收到的原始 HTTP body 位元組，依序串接。每次投遞都有當次時間戳與簽章。簽章金鑰輪替後 24 小時內同時送出新、舊簽章，新金鑰的簽章在前。24 小時內再次輪替時，更早的金鑰立即停用。各值可獨立出現於同名標頭，也可由中介以逗號合併。收端有任一有效簽章即可驗證。

收端拒絕時間戳與現在相差超過 300 秒的投遞，並確認事件 ID 標頭等於信封 ID。驗證成功後，以事件 ID 做持久化去重；重複送達的已處理事件可直接回 2xx。以下 Go 範例由呼叫端傳入原始 body 與目前可用的簽章金鑰。

```go
package receiver

import (
    "crypto/hmac"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "net/http"
    "strconv"
    "strings"
    "time"
)

func verifyEvent(h http.Header, body []byte, now time.Time, signingKeys [][]byte) bool {
    sent := h.Get("X-Gateway-Event-Timestamp")
    seconds, err := strconv.ParseInt(sent, 10, 64)
    if err != nil || seconds < 0 || strconv.FormatInt(seconds, 10) != sent {
        return false
    }
    skew := now.Sub(time.Unix(seconds, 0))
    if skew < -300*time.Second || skew > 300*time.Second {
        return false
    }

    var valid bool
    for _, key := range signingKeys {
        mac := hmac.New(sha256.New, key)
        mac.Write([]byte(sent + "."))
        mac.Write(body)
        expected := mac.Sum(nil)
        for _, line := range h.Values("X-Gateway-Signature") {
            for _, part := range strings.Split(line, ",") {
                value, ok := strings.CutPrefix(strings.TrimSpace(part), "v1=")
                if !ok || len(value) != 64 || value != strings.ToLower(value) {
                    continue
                }
                signature, err := hex.DecodeString(value)
                if err == nil && hmac.Equal(signature, expected) {
                    valid = true
                }
            }
        }
    }
    if !valid {
        return false
    }
    var envelope struct {
        ID string `json:"id"`
    }
    return json.Unmarshal(body, &envelope) == nil &&
        envelope.ID != "" && envelope.ID == h.Get("X-Gateway-Event-ID")
}
```

## 交易與重試

事件與狀態變更同交易寫入 outbox。交易回滾時沒有事件。多個投遞器以 `FOR UPDATE SKIP LOCKED` 分配待送紀錄，每個匹配的訂閱獨立追蹤。投遞具至少一次語意，收端可能收到相同事件 ID。

HTTP 2xx 表示成功。非 2xx、網路錯誤或 10 秒逾時均重試。首個間隔 30 秒，此後倍增，最大 1 小時。從首次投遞起累計 24 小時後標為 `dead`。手動重送重新排入既有事件，沿用原事件 ID，使用新的投遞時間戳與簽章，並重新計算 24 小時。訂閱停用時回 409。
