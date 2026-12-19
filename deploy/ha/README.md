# 本機 HA 部署與驗收

從儲存庫根目錄執行。需要本機 Docker Engine、Compose v2、Bash、OpenSSL、Python 3 與 curl。首次建置需下載基礎映像、Go 與 npm 相依套件。

## 一次性驗收

```bash
deploy/ha/verify-ha.sh
```

腳本以獨立的 Compose project、隔離後端網路、資料卷及隨機憑證啟動兩個 `--mode=all` Gateway。優先使用下表的回環連接埠，若已占用則選用其他空閒埠。驗證空 PostgreSQL 的 Flyway V1 migrate/validate、既有庫 validate、MinIO 私有 bucket 與 HTTPS 入口、兩條 HTTP 路徑的 upstream 及 JWKS 公鑰一致性。停止第一個 Gateway 後，兩條路徑都必須繼續由第二個 Gateway 回應。結束時執行 `docker compose down -v`，並檢查本次 project 的容器、網路、資料卷皆已移除。

## 持續運行的本機叢集

依本機部署入口管理憑證與設定。首次建立時，可在 Git 忽略的目錄建立專用 Compose 環境檔。兩個 Gateway 共用加密金鑰與簽章種子，重啟沿用原值。

```bash
mkdir -p local/ha
(
  umask 077
  set -o noclobber
  cat > local/ha/compose.env <<EOF
HA_POSTGRES_PASSWORD=$(openssl rand -hex 24)
HA_REDIS_PASSWORD=$(openssl rand -hex 24)
HA_MINIO_ACCESS_KEY=$(openssl rand -hex 12)
HA_MINIO_SECRET_KEY=$(openssl rand -hex 24)
HA_ENCRYPTION_KEY=$(openssl rand -base64 32)
HA_SIGNING_SEED=$(openssl rand -base64 32)
EOF
)

docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml build gateway-1
docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml up -d --wait
```

Flyway 完成 migrate 與 validate 後才啟動 Gateway。MinIO TLS 服務建立供本機使用的自簽憑證與獨立信任資料卷，MinIO 初始化服務透過 HTTPS 建立 `corgi-artifacts` bucket。後端容器位於 internal network。Nginx 同時連接入口網路，負責 HTTP 負載平衡及 PostgreSQL、Redis、MinIO 的本機 TCP 轉送。

| 服務 | 預設本機端點 | 環境檔可指定的連接埠 |
| --- | --- | --- |
| Gateway LB | `http://127.0.0.1:18080` | `HA_HTTP_PORT` |
| PostgreSQL 16 | `127.0.0.1:15432` | `HA_POSTGRES_PORT` |
| Redis 7 | `127.0.0.1:16379` | `HA_REDIS_PORT` |
| MinIO | `https://127.0.0.1:19000` | `HA_MINIO_PORT` |

Gateway 目前提供 `/v1/.well-known/jwks.json` 作為控制面探測端點。Nginx 將 `/healthz` 轉送到相同的 JWKS 端點，回傳實際的 Gateway HTTP 狀態及 JSON。`X-Corgi-Upstream` 標頭供本機驗收確認回應實例。管理 UI 位於 `/admin/`。此拓樸驗證 Gateway 層的 HA，PostgreSQL、Redis 與 MinIO 各有一個本機服務實例。

當 Gateway 容器重新建立且 IP 位址改變時，待兩個實例就緒後執行 `docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml exec nginx nginx -s reload`，更新負載平衡的 upstream 位址。

使用 `docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml down` 停止持續部署並保留資料卷。一次性驗收透過獨立 project 自動移除其資料卷。

## 單一映像檔

```bash
docker build -t corgi:local .
docker run --rm corgi:local --help
```

映像檔內含 `corgi-gateway`、`corgi-node`、`corgi-worker-mcp`、`corgi`、`connector` 及管理 UI。依 [Gateway 設定](../../cmd/corgi-gateway/README.md)注入連線與金鑰後，以 `--mode=all`、`--mode=control-plane`、`--mode=data-plane` 或 `--mode=worker` 啟動同一映像檔的 Gateway。使用 `--entrypoint corgi-node` 等方式啟動其餘執行檔。
