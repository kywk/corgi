# Corgi 消費端事件 v1

本契約定義消費端治理與預算事件的信封與目錄。管理路由使用 [HTTP v1](http-v1.md#消費端治理管理路由) 的身分、作用域與錯誤格式。機器可讀定義及合成案例見 [OpenAPI](openapi-v1.json) 和[契約 fixture](fixtures/consumer-governance/README.md)。

## 信封

Gateway 以 JSON POST 投遞事件，`Content-Type` 為 `application/json`。時間使用 UTC RFC 3339。事件 ID 唯一，同一事件的重試及重送沿用原 ID、`occurred_at`、信封及資料。

```json
{
  "id": "evt-suspension",
  "type": "key.suspended",
  "version": 1,
  "occurred_at": "2026-12-08T00:00:00Z",
  "workspace_id": "reports",
  "subject": {"kind": "key", "id": "key-sample", "lineage_id": "key-sample-root"},
  "data": {"reason_code": "idle"}
}
```

`workspace_id` 與 `project_id` 標示事件所屬範圍；Workspace 層級的 Key 生命週期、申請及複核事件省略 `project_id`。專案預算、`key.cost_warning` 及專案狀態事件保留 `project_id`。`subject.kind` 與 `subject.id` 識別事件主體，有譜系時附上 `subject.lineage_id`。接收端依 `type` 和 `version` 解讀 `data`。信封及資料只含治理中繼資料。

## 事件目錄

| 事件 | 觸發 | `data` |
| --- | --- | --- |
| `budget.warning` | Project 預算進入警示，每週期一次 | `currency`、`period_start`、`estimated_micros`、`limit_micros` |
| `budget.exhausted` | Project 預算進入硬上限，每週期一次 | `currency`、`period_start`、`estimated_micros`、`limit_micros` |
| `key.cost_warning` | 譜系成本超過軟性門檻，每週期一次 | `currency`、`period_start`、`estimated_micros`、`warning_micros` |
| `key.expiring` | Key 到期前 30、7、1 天 | `expires_at` |
| `key.idle` | 達閒置通知門檻 | `last_used_at`（可為 `null`）、`suspend_at` |
| `key.suspended` | 暫停 Key | `reason_code` |
| `key.resumed` | 恢復 Key | `reason_code` |
| `key.revoked` | 撤銷 Key | `reason_code` |
| `key.rotation_completed` | 重疊期到期並撤銷舊 Key | `successor_key_id` |
| `key.leaked` | 外洩通報命中 | `source` |
| `key.pending_approval` | 申請單建立 | `request_id`、`status:pending` |
| `key.request_decided` | 申請單核准、駁回或失效 | `request_id`、`status`（`approved`、`rejected`、`expired`） |
| `key.handover_pending` | 離職或手動標記待交接 | `previous_owner_actor_id`、`due_at` |
| `review.due` | 複核到期提醒 | `review_id`、`due_at` |
| `review.overdue` | 複核逾期 | `review_id`、`due_at` |
| `project.status_changed` | Project 狀態變更 | `status`、`reason` |

幣別採三碼大寫，`*_micros` 是十進位非負整數字串。

## 訂閱與投遞管理

所有方法的路徑以 `/v1/admin` 開頭，需要 `event.subscription.write`。

| 方法與後綴 | 請求 | 成功回應 |
| --- | --- | --- |
| PUT `/event-subscriptions/{id}` | `url`、`event_types`、`enabled`、選用 `workspace_id` 與 `project_id` | 200 EventSubscription。首次建立時另附一次性 `secret` |
| POST `/event-subscriptions/{id}/rotate-secret` | | 200，含一次性 `secret` |
| GET `/event-subscriptions/{id}/deliveries` | | 200 `{deliveries:[EventDelivery]}`，最近 200 筆 |
| POST `/event-deliveries/{id}/redeliver` | | 202 EventDelivery，重新排入投遞 |

EventSubscription 包含 `id`、`url`、`event_types`、`workspace_id`、`project_id`、`enabled`。範圍欄位未指定時，請求可省略或填入 `null`，回應使用 `null`。指定 `project_id` 時須同時提供 `workspace_id`。只指定 Workspace 時，匹配該 Workspace 本身及其下所有 Project 的事件。兩個欄位都未指定時使用全域範圍。管理訂閱與投遞需要所選範圍的有效授權。

訂閱網址必須使用 HTTPS。隔離測試可依 Gateway 設定開放 HTTP loopback。

投遞紀錄由新到舊列出最近 200 筆。EventDelivery 包含 `id`、`eventId`、`status`、`attempts`、`lastStatus`、`nextAttemptAt`。`status` 為 `pending`、`delivered` 或 `dead`。`lastStatus` 為最近一次收到的 HTTP 狀態，尚未收到回應時為 `null`。`nextAttemptAt` 只對待投遞紀錄有值。輪替金鑰、查詢紀錄與重送只用 ID 指定對象，因此訂閱 ID 不可在多個 Project 重複，否則回 409。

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
