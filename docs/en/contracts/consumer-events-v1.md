# Event notifications v1

English | [繁體中文](../../../contracts/consumer-events-v1.md)

Corgi notifies you of state changes in a project through webhooks. For admin operations and field definitions, see event-subscriptions in [OpenAPI](../../../contracts/openapi-v1.json). A2A push settings use the same delivery and signing, but only receive events of the given task.

## Envelope

Events are delivered by POST as JSON, with times in UTC RFC 3339. Retries and redeliveries of an event keep its original `id` and content.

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

Receivers interpret `subject` and `data` by `type` and `version` and ignore fields they do not recognize. New event types may be added later and are sent only to receivers that subscribe to them. The content has only identifiers and states, never task input, results or credentials.

## Event catalog

| Type | Trigger | `subject` | `data` |
| --- | --- | --- | --- |
| `task.updated` | A task's state changes | `taskId`, `topic` | `status`, with the same values as A2A states |
| `publication.changed` | A published target goes live, changes version or is disabled after review | `alias` | `revision`, `enabled` |

`topic` is for matching A2A push internally. Receivers do not need it.

## Subscriptions and delivery

| Method and path | Description |
| --- | --- |
| `PUT /v1/admin/event-subscriptions/{id}` | Sends `workspaceId`, `projectId`, `url`, `eventTypes` and `enabled`. The first creation returns a one-time `secret` |
| `GET /v1/admin/event-subscriptions` | Lists the subscriptions you may manage |
| `POST /v1/admin/event-subscriptions/{id}/rotate-secret` | Returns a new one-time `secret` |
| `GET /v1/admin/event-subscriptions/{id}/deliveries` | The last 200 deliveries, newest first |
| `POST /v1/admin/event-deliveries/{id}/redeliver` | Queues the delivery again |

Each subscription belongs to one project. Its URL must be HTTPS and cannot point to an internal network. Rotating the key, querying and redelivering identify the target by ID only. If a subscription ID exists in several projects, 409 is returned.

A delivery's `status` is `pending`, `delivered` or `dead`. `lastStatus` is the most recent HTTP status received, or `null` if there has been no response.

## Signature and verification

| Header | Value |
| --- | --- |
| `X-Gateway-Event-ID` | The envelope's `id` |
| `X-Gateway-Event-Timestamp` | Unix seconds of this delivery, as a decimal integer |
| `X-Gateway-Signature` | `v1=` followed by 64 lowercase hexadecimal characters of HMAC-SHA256 |

The signed input is the original timestamp header string, one ASCII period and the original HTTP body bytes received, joined in that order. Each delivery has its own timestamp and signature. For 24 hours after the signing key is rotated, both the new and old signatures are sent, the new one first. If it is rotated again within 24 hours, the older key stops working immediately. Values may appear in separate headers of the same name or be joined with commas by an intermediary. One valid signature is enough.

Receivers reject deliveries whose timestamp differs from now by more than 300 seconds, and confirm that the event ID header equals the envelope ID. After successful verification, deduplicate by event ID in persistent storage. If a processed event arrives again, return 2xx directly. In this Go example, the caller passes the original body and the signing keys currently valid.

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

## Transactions and retries

An event is written to the outbox in the same transaction as the state change. If the transaction rolls back, there is no event. Several deliverers share pending records with `FOR UPDATE SKIP LOCKED`, and each matching subscription is tracked separately. Delivery is at least once, so a receiver may see the same event ID again.

HTTP 2xx means success. Anything else, a network error or a 10-second timeout is retried. The first interval is 30 seconds and then doubles up to 1 hour. A delivery is marked `dead` 24 hours after its first attempt. Manual redelivery queues the existing event with its original event ID, a new delivery timestamp and signature, and a new 24-hour period. If the subscription is disabled, 409 is returned.
