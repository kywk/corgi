# 純地端高可用（HA）架構與 Modular Monolith 模組拆分

為滿足純地端多實例高可用（HA）與水平擴展需求，Corgi 全面移除全域單一 PostgreSQL Advisory Lock（`pg_advisory_xact_lock`）、請求路徑內聯全庫掃描（`op.expire()`）、記憶體 Rate Limiter 與本地磁碟 Artifact 假設；地端底座標準化為 **PostgreSQL HA（Patroni + PgBouncer，`jackc/pgx/v5`）+ Redis HA（Sentinel／Cluster）+ S3 相容物件儲存（MinIO）**，並將原本 6 萬行的 `internal/gateway` 拆分為具嚴格 Bounded Context 的 **Modular Monolith**（支援以 `--mode=all | control-plane | data-plane | worker` 分角色部署）。

## Considered Options

- **純 PostgreSQL 最小依賴（不引入 Redis）**：雖可減少一個地端中介軟體，但 Corgi 同時具備跨實例 API 限流與多實例 Worker 長連線（Outbound Session）即時派發需求；單靠 `pq.Listener` 在數千連線斷線重連時易引發驚群效應，因此決定引入 Redis HA 專門承擔分散式限流、Session 路由與 Pub/Sub。
- **拆分為多個獨立微服務進程（含內部 RPC）**：在純地端環境下會大幅增加服務發現、部署拓樸與分散式交易成本；採 Modular Monolith 搭配單一映像檔多模式啟動，既能強制程式模組解耦與流量隔離，又能保持地端維運單純。

## Consequences

- 任務領件改採 PostgreSQL row-level `SELECT ... FOR UPDATE SKIP LOCKED`，過期回收與事件 Webhook 派發移至獨立背景 Worker（不再於 DB Transaction 內等待外部 HTTP）。
- Flyway 遷移重新整併為單一乾淨的 `V1__baseline.sql`，不提供舊資料遷移或回填腳本。
- 多實例部署強制要求共享 S3／MinIO 與 Redis HA，徹底消除單點故障。
