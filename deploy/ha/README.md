# Local HA deployment and verification

English | [繁體中文](README.zh-TW.md)

Run these from the repository root. You need a local Docker Engine, Compose v2, Bash, OpenSSL, Python 3 and curl. The first build downloads base images and Go and npm dependencies.

Object storage uses [Silo](https://github.com/pgsty/silo), a community-maintained fork of MinIO, and keeps the `MINIO_*` settings and the `mc` command. To use another image, set `HA_MINIO_IMAGE` to one that includes `mc`. If you only want to try Corgi, use the [local trial](../README.md#try-it-locally), which does not need object storage.

## One-time verification

```bash
deploy/ha/verify-ha.sh
```

The script starts two `--mode=all` Gateways with its own Compose project, an isolated backend network, a temporary data directory (by default in `~/workspace/tests/corgi/ha`, changeable with `GATEWAY_TEST_ROOT`) and random credentials. It prefers the loopback ports in the table below and picks other free ports if they are taken. It checks Flyway migrate/validate on an empty PostgreSQL, validate on an existing database, the private MinIO bucket and HTTPS entry point, the upstreams of two HTTP paths, and that the JWKS public keys match. After the first Gateway stops, both paths must keep being served by the second. At the end it runs `docker compose down -v` and checks that this project's containers, networks and volumes are all gone.

## A local cluster that keeps running

Manage credentials and settings as your local deployment requires. For a first setup, you can create a dedicated Compose environment file in a Git-ignored directory. Both Gateways share the encryption key and signing seed. Keep the same values across restarts.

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

The same file can also set these optional values. `verify-ha.sh` uses the same variables.

| Variable | Default |
| --- | --- |
| `HA_DB_NAME`, `HA_DB_USER` | `corgi` |
| `HA_S3_BUCKET`, `HA_S3_REGION` | `corgi-artifacts`, `us-east-1` |
| `HA_POSTGRES_IMAGE`, `HA_REDIS_IMAGE`, `HA_MINIO_IMAGE`, `HA_NGINX_IMAGE`, `FLYWAY_IMAGE` | See [docker-compose.yml](docker-compose.yml) |

The Gateways start only after Flyway completes migrate and validate. The MinIO TLS service creates a self-signed certificate for local use and a separate trust volume, and the MinIO init service creates the `corgi-artifacts` bucket over HTTPS. Backend containers sit on an internal network. Nginx also joins the ingress network to balance HTTP load and forward local TCP to PostgreSQL, Redis and MinIO.

| Service | Default local endpoint | Port variable |
| --- | --- | --- |
| Gateway LB | `http://127.0.0.1:18080` | `HA_HTTP_PORT` |
| PostgreSQL 16 | `127.0.0.1:15432` | `HA_POSTGRES_PORT` |
| Redis 7 | `127.0.0.1:16379` | `HA_REDIS_PORT` |
| MinIO | `https://127.0.0.1:19000` | `HA_MINIO_PORT` |

The Gateway reports liveness at `/healthz` and the availability of PostgreSQL and Redis at `/readyz`. Nginx forwards both directly. The `X-Corgi-Upstream` header shows which instance answered. The admin UI is at `/admin/`. This topology verifies HA at the Gateway layer. PostgreSQL, Redis and MinIO each have one local instance.

If a Gateway container is recreated and its IP address changes, wait until both instances are ready, then run `docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml exec nginx nginx -s reload` to refresh the load balancer's upstream addresses.

Use `docker compose --env-file local/ha/compose.env -f deploy/ha/docker-compose.yml down` to stop the cluster and keep its volumes. The one-time verification removes its containers and data directory when it ends. To keep data in specific directories, set `HA_POSTGRES_DATA`, `HA_REDIS_DATA`, `HA_MINIO_DATA`, `HA_MINIO_CERTS` and `HA_MINIO_CA` to absolute paths.

## Single image

```bash
docker build -t corgi:local .
docker run --rm corgi:local --help
```

The image contains `corgi-gateway`, `corgi` and the admin UI. After providing connections and keys as described in [Gateway configuration](../../cmd/corgi-gateway/README.md), start a Gateway from the same image with `--mode=all`, `--mode=control-plane`, `--mode=data-plane` or `--mode=worker`. Use `--entrypoint corgi` to run the CLI.
