# 地端 HA 執行與驗收

[四種啟動模式](../../README.md)共用同一份 Flyway V1 與密鑰設定。先在空庫 migrate、validate，再啟動服務。多副本使用一致的外部 URL、金鑰 ID、簽章種子及加密金鑰。

## 路由與狀態

- 負載平衡器後放至少兩個 all 副本，或分別為控制面、資料面和背景工作提供備援。代理覆寫 X-Forwarded-Proto，保留對外前綴資訊，轉送至 Gateway 時移除部署前綴。
- 分流時，專案 agents 清單與單一 alias 的 GET 送控制面。alias 下的 Card、http、a2a 以及專案 mcp 送資料面。管理、JWKS、佈建與節點請求送控制面。允許 A2A SSE，關閉串流緩衝，調整代理閒置逾時。
- PostgreSQL HA（Patroni、PgBouncer）保存任務與租約。排程採短交易和 FOR UPDATE SKIP LOCKED。背景 worker 回收過期租約，從交易式 outbox 投遞事件。
- Redis HA 供跨實例路由及限流。Sentinel 部署另設 `GATEWAY_REDIS_MASTER`，視需要注入 `GATEWAY_REDIS_PASSWORD`、`GATEWAY_REDIS_SENTINEL_PASSWORD`。所有資料面副本使用同一 MinIO 叢集與 bucket。

## 測試環境驗收清單

1. 讓兩個節點競爭同一筆任務，確認只有一份有效租約。切換[節點心跳](../guides/outbound-sessions-deploy.md)所用的 Gateway，確認心跳不延長執行租約，逾期 finish 回 409。
2. 輪流由不同副本查詢同一任務與成果，驗證輸出與回條。以同一把 Key 分散請求，檢查總限流與稽核紀錄。
3. 將[SDK 逾時](../guides/consumer-integration.md#三語-sdk-串流)及執行租約設為足夠長，維持超過 90 秒的 SSE 和模型呼叫，確認代理不提早斷線。模擬 Webhook 失敗，確認重送期間仍可領件。
4. 執行[子專案隔離](../../examples/subproject-provisioning/README.md)，並以未授權的 Workspace 憑證測試拒絕。分別記錄可用性、復原時間與拒絕結果。

以上是[架構目標](../adr/0016-on-prem-ha-modular-monolith.md)的驗收條件。各環境的實測紀錄存放在版本控制外。
