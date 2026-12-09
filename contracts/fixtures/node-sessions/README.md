# node-sessions-v1 fixtures

[節點 session v1 契約](../../node-sessions-v1.md)的範例資料，供實作任務與測試共用。只由 OS01 寫入，變更須先回報 PM。`contracts/node_sessions_test.go` 以嚴格模式（拒絕未知欄位）解析全部檔案，並檢查語意規則。內容不含 token、Authorization 標頭或推論正文，憑證與正文以 `<issued-once>`、`<redacted>` 佔位。

| 檔案 | 涵蓋 | 使用任務 |
| --- | --- | --- |
| `endpoints.json` | 新端點清單與 operationId、端點與 operationId | OS02、OS03、OS09 |
| `session-open.json` | 節點與推論供應服務開 session 的請求與回應、開 session 的錯誤（未報到、版本、revision 衝突、他人 token、容量保護） | OS03、OS04、OS05、OS09、OS10 |
| `transports.json` | WebSocket 訊框與升級、長輪詢請求與回應、等待時間公式、各 `wake_reason` 的 `state`（節點 6 種、Provider 5 種）、傳輸備援規則 | OS02、OS03、OS04、OS05、OS10 |
| `session-end.json` | `session_superseded`、`session_expired`、`transport_replaced`、`unauthenticated`、無效訊息、容量保護、重連退避；兩種傳輸的表現與客戶端動作 | OS02、OS03、OS04、OS05、OS10 |
| `manager-pools.json` | Manager 管理端設定、群組宣告與縮減、`/claim` 的 `worker_pool`／`worker_slot`（成功、204、名額錯誤、參數錯誤）、5 + 1 派工、同名模型依 Provider 派工、attempt 追查欄位 | OS05、OS06、OS07、OS08、OS11 |
| `provider-calls.json` | `outbound` Provider 設定、憑證核發／輪替／撤銷、提供／接受／結果、`succeeded`／`failed`／`unknown`／`not_sent` 各狀態與收據、呼叫狀態機、名額共同管理、時間參數 | OS09、OS10、OS11 |
| `model-long-call.json` | `GATEWAY_MODEL_CALL_TIMEOUT`、`/model` 的 `202` 與 `X-Gateway-Model-Wait`、未帶標頭的同步行為、經 60 秒 Proxy 的 4 分鐘推論 | OS04、OS05、OS09 |

重跑：`go test -race -count=1 ./contracts/...`
