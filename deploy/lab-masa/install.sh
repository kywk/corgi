#!/usr/bin/env bash
set -euo pipefail
umask 077
stage=$1
release=$2
[[ $(id -u) == 0 && $(uname -m) == x86_64 ]]
[[ $stage =~ ^/nfs/src/corgi/\.incoming\.[[:alnum:]]+$ && $release =~ ^lab-[a-f0-9]{12}$ ]]
[[ $(findmnt -n -T /nfs/src -o TARGET) == /nfs/src && $(findmnt -n -T /nfs/var -o TARGET) == /nfs/var ]]
[[ $(docker info --format '{{.DockerRootDir}}') == /nfs/var/docker ]]
docker ps -a --format '{{.Names}}' | grep -x lab-postgres >/dev/null
[[ $(docker inspect -f '{{.State.Health.Status}}' lab-postgres) == healthy ]]
cd /nfs/src/corgi
exec 9>.deploy.lock
flock -n 9
(cd "$stage"; sha256sum -c SHA256SUMS)
docker load -i "$stage/image.tar.gz"
[[ $(docker image inspect -f '{{.Os}}/{{.Architecture}}' "corgi:$release") == linux/amd64 ]]
runuser -u masa -- /nfs/src/postgresql/create-project.sh corgi
install -d -m 0700 secrets /nfs/var/corgi/backups
if [[ ! -f secrets/encryption-key ]]; then
    count=$(docker exec -u postgres lab-postgres psql -XqAtd app_corgi -c "SELECT count(*) FROM pg_tables WHERE schemaname='public'")
    [[ $count == 0 ]] || { echo 'Restore the existing Corgi encryption key before redeploying.' >&2; exit 1; }
    openssl rand -base64 32 > secrets/encryption-key
fi
if [[ ! -f secrets/admin-token ]]; then openssl rand -hex 32 > secrets/admin-token; fi
source /nfs/src/postgresql/credentials/app_corgi.env
[[ $PGPASSWORD =~ ^[a-f0-9]{64}$ ]]
{
    printf 'GATEWAY_DATABASE_URL=postgres://%s:%s@%s:%s/%s?sslmode=disable\n' "$PGUSER" "$PGPASSWORD" "$PGHOST" "$PGPORT" "$PGDATABASE"
    printf 'GATEWAY_ADMIN_TOKEN=%s\n' "$(cat secrets/admin-token)"
    printf 'GATEWAY_ENCRYPTION_KEY=%s\n' "$(cat secrets/encryption-key)"
} > "$stage/service.env"
install -m 0600 "$stage/service.env" secrets/service.env
stamp=$(date -u +%Y%m%dT%H%M%SZ)
backup=/nfs/var/corgi/backups/$stamp
mkdir -m 0700 "$backup"
if [[ -f compose.yml ]]; then
    cp -p compose.yml .env "$backup/"
    docker exec -u postgres lab-postgres pg_dump -Fc -d app_corgi > "$backup/app_corgi.dump"
fi
printf 'CORGI_RELEASE=%s\n' "$release" > "$stage/release.env"
compose=(docker compose --env-file "$stage/release.env" -f "$stage/compose.yml")
"${compose[@]}" config --quiet
if ! "${compose[@]}" up -d --no-build --pull never --wait --wait-timeout 90; then
    if [[ -f "$backup/compose.yml" ]]; then docker compose --env-file "$backup/.env" -f "$backup/compose.yml" up -d --no-build --pull never; fi
    exit 1
fi
# Only update the named block in the lab vhost, keeping the existing bind-mounted inode.
active=/nfs/src/lab-masa/conf.d/default.conf
cp -p "$active" "$backup/default.conf"
python3 - "$stage/locations.conf" "$active" "$stage/candidate.conf" <<'PY'
from pathlib import Path
import re, sys
snippet, active, output = map(Path, sys.argv[1:])
text = active.read_text()
start = "    # BEGIN CORGI LAB\n"
end = "    # END CORGI LAB\n"
if start in text:
    assert text.count(start) == text.count(end) == 1
    before, tail = text.split(start)
    _, after = tail.split(end)
    candidate = before + snippet.read_text() + after
else:
    assert "/corgi/" not in text
    marker = "    location /whippet/ {"
    assert text.count(marker) == 1
    before, after = text.split(marker)
    assert re.findall(r"(?m)^\s*server_name\s+([^;]+);", before)[-1] == "lab-masa.nanshan.com.tw"
    candidate = before + snippet.read_text() + "\n" + marker + after
output.write_text(candidate)
PY
if ! cmp -s "$stage/candidate.conf" "$active"; then
    cmp -s "$backup/default.conf" "$active" || { echo 'Edge configuration changed concurrently'; exit 1; }
    cat "$stage/candidate.conf" > "$active"
    if ! docker exec lab-masa-nginx nginx -t || ! docker exec lab-masa-nginx nginx -s reload; then
        cat "$backup/default.conf" > "$active"
        docker exec lab-masa-nginx nginx -t && docker exec lab-masa-nginx nginx -s reload
        exit 1
    fi
fi
install -m 0644 "$stage/compose.yml" compose.yml
install -m 0600 "$stage/release.env" .env
printf '%s\n' "Corgi release $release ready; edge backup $backup"
