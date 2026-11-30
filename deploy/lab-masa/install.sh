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
(cd "$stage" && sha256sum -c SHA256SUMS)

active=/nfs/src/lab-masa/conf.d/default.conf
edge=lab-masa-nginx
project=corgi-lab
image=corgi:$release
work=$(mktemp -d "$PWD/.deploy.XXXXXXXX")
image_attempted=0
env_changed=0
app_attempted=0
edge_changed=0
release_changed=0

reload_edge() {
    docker exec "$edge" nginx -t && docker exec "$edge" nginx -s reload
}

restore_edge() {
    # Keep the existing bind-mounted inode.
    cat "$backup/default.conf" > "$active" && reload_edge
}

restore_file() {
    if [[ -f $1 ]]; then
        cp -p -- "$1" "$2"
    else
        rm -f -- "$2"
    fi
}

restore() {
    local action=$1
    shift
    "$@" || printf 'Corgi rollback failed: %s\n' "$action" >&2
}

finish() {
    local status=$? tag_restored=1
    trap '' HUP INT PIPE TERM
    set +e
    if ((status != 0)); then
        if ((release_changed)); then
            restore 'restore compose.yml' restore_file "$backup/compose.yml" compose.yml
            restore 'restore .env' restore_file "$backup/.env" .env
        fi
        if ((app_attempted)) && [[ -z $previous_container ]]; then
            # Compose may need the candidate service env file to remove its container.
            restore 'remove candidate container' "${candidate[@]}" down
        fi
        if ((env_changed)); then
            restore 'restore service.env' restore_file "$work/previous-service.env" secrets/service.env
        fi
        if ((image_attempted)) && [[ -n $saved_tag_image ]]; then
            if ! docker tag "$saved_tag_image" "$image"; then
                printf 'Corgi rollback failed: restore image tag %s\n' "$image" >&2
                tag_restored=0
            fi
        fi
        if ((app_attempted)) && [[ -n $previous_container ]]; then
            if ((tag_restored)) || [[ $previous_ref != "$image" ]]; then
                restore 'restore previous container' "${previous[@]}" "${previous_up[@]}"
            fi
        fi
        if ((edge_changed)); then
            restore 'restore nginx configuration' restore_edge
        fi
    fi
    if ! rm -rf -- "$work" && ((status == 0)); then status=1; fi
    exit "$status"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 141' PIPE
trap 'exit 143' TERM

# Check the persistent admin configuration before loading the candidate image.
python3 "$stage/render_admin_config.py" secrets/admin-config.json > "$work/service.env"

validate_edge_candidate() {
    local mounts source_path target_path matched= edge_path= edge_image
    mounts=$(docker inspect -f '{{range .Mounts}}{{printf "%s\t%s\n" .Source .Destination}}{{end}}' "$edge")
    while IFS=$'\t' read -r source_path target_path; do
        if [[ $active == "$source_path" || $active == "$source_path/"* ]] &&
            ((${#source_path} > ${#matched})); then
            matched=$source_path
            edge_path=$target_path${active#"$source_path"}
        fi
    done <<< "$mounts"
    if [[ -z $edge_path ]]; then
        printf 'Could not locate the nginx bind mount. Validation will run before reload.\n' >&2
        return 0
    fi
    edge_image=$(docker inspect -f '{{.Image}}' "$edge")
    docker run --rm --pull never --network "container:$edge" --volumes-from "$edge:ro" \
        --mount "type=bind,source=$work/candidate.conf,target=$edge_path,readonly" \
        --entrypoint nginx "$edge_image" -t
}

install -d -m 0700 secrets /nfs/var/corgi/backups
stamp=$(date -u +%Y%m%dT%H%M%SZ)
backup=$(mktemp -d "/nfs/var/corgi/backups/$stamp.XXXXXXXX")
cp -p "$active" "$backup/default.conf"
cp -p "$backup/default.conf" "$work/candidate.conf"
python3 - "$stage/locations.conf" "$backup/default.conf" "$work/candidate.conf" <<'PY'
from pathlib import Path
import re, sys
snippet, active, output = map(Path, sys.argv[1:])
text = active.read_text()
start = "    # BEGIN CORGI LAB\n"
end = "    # END CORGI LAB\n"
if start in text or end in text:
    if text.count(start) != 1 or text.count(end) != 1 or text.index(start) > text.index(end):
        raise SystemExit("Expected a single CORGI LAB block in the lab nginx configuration.")
    before, tail = text.split(start)
    _, after = tail.split(end)
    candidate = before + snippet.read_text() + after
else:
    marker = "    location /whippet/ {"
    if "/corgi/" in text or text.count(marker) != 1:
        raise SystemExit("Could not locate the insertion point for the CORGI LAB block.")
    before, after = text.split(marker)
    names = re.findall(r"(?m)^\s*server_name\s+([^;]+);", before)
    if not names or names[-1] != "lab-masa.nanshan.com.tw":
        raise SystemExit("The insertion point is outside the lab nginx virtual host.")
    candidate = before + snippet.read_text() + "\n" + marker + after
output.write_text(candidate)
PY
if ! cmp -s "$work/candidate.conf" "$backup/default.conf"; then
    validate_edge_candidate
fi

# Keep rollback inputs outside the upload directory, which the caller may clean up.
cp "$stage/compose.yml" "$work/compose.yml"
printf 'CORGI_RELEASE=%s\n' "$release" > "$work/release.env"
unset CORGI_RELEASE
compose=(docker compose --project-name "$project" --project-directory "$PWD")
candidate=("${compose[@]}" --env-file "$work/release.env" -f "$work/compose.yml")
up=(up -d --no-build --pull never --wait --wait-timeout 90)
if [[ -e compose.yml || -e .env ]]; then
    cp -p compose.yml .env "$backup/"
fi
previous_container=$(docker ps -aq --filter "label=com.docker.compose.project=$project" \
    --filter label=com.docker.compose.service=corgi)
saved_tag_image=$(docker image ls --no-trunc -q "$image")
if [[ -n $previous_container ]]; then
    if [[ $previous_container == *$'\n'* || ! -f $backup/compose.yml ]]; then
        printf 'Could not identify one previous Corgi container with saved release files.\n' >&2
        exit 1
    fi
    previous=("${compose[@]}" --env-file "$backup/.env" -f "$backup/compose.yml")
    "${previous[@]}" config --quiet
    previous_state=$(docker inspect -f '{{.Image}} {{.Config.Image}} {{.State.Running}}' "$previous_container")
    read -r previous_image previous_ref previous_running <<< "$previous_state"
    if [[ $previous_ref == "$image" ]]; then saved_tag_image=$previous_image; fi
    previous_up=("${up[@]}")
    if [[ $previous_running == false ]]; then
        previous_up=(up --no-start --force-recreate --no-build --pull never)
    fi
fi

image_attempted=1
docker load -i "$stage/image.tar.gz"
[[ $(docker image inspect -f '{{.Os}}/{{.Architecture}}' "$image") == linux/amd64 ]]
runuser -u masa -- /nfs/src/postgresql/create-project.sh corgi
if [[ -f $backup/compose.yml ]]; then
    docker exec -u postgres lab-postgres pg_dump -Fc -d app_corgi > "$backup/app_corgi.dump"
fi
if [[ ! -f secrets/encryption-key ]]; then
    count=$(docker exec -u postgres lab-postgres psql -XqAtd app_corgi -c "SELECT count(*) FROM pg_tables WHERE schemaname='public'")
    [[ $count == 0 ]] || { echo 'Restore the existing Corgi encryption key before redeploying.' >&2; exit 1; }
    openssl rand -base64 32 > "$work/encryption-key"
    mv -- "$work/encryption-key" secrets/encryption-key
fi
if [[ ! -f secrets/admin-token ]]; then
    openssl rand -hex 32 > "$work/admin-token"
    mv -- "$work/admin-token" secrets/admin-token
fi
source /nfs/src/postgresql/credentials/app_corgi.env
[[ $PGPASSWORD =~ ^[a-f0-9]{64}$ ]]
admin_token=$(< secrets/admin-token)
encryption_key=$(< secrets/encryption-key)
{
    printf 'GATEWAY_DATABASE_URL=postgres://%s:%s@%s:%s/%s?sslmode=disable\n' "$PGUSER" "$PGPASSWORD" "$PGHOST" "$PGPORT" "$PGDATABASE"
    printf 'GATEWAY_ADMIN_TOKEN=%s\n' "$admin_token"
    printf 'GATEWAY_ENCRYPTION_KEY=%s\n' "$encryption_key"
} >> "$work/service.env"
if [[ -f secrets/service.env ]]; then
    cp -p secrets/service.env "$work/previous-service.env"
fi

env_changed=1
mv -f -- "$work/service.env" secrets/service.env
"${candidate[@]}" config --quiet
app_attempted=1
"${candidate[@]}" "${up[@]}"
if ! cmp -s "$backup/default.conf" "$active"; then
    printf 'Edge configuration changed concurrently.\n' >&2
    exit 1
fi
if ! cmp -s "$work/candidate.conf" "$active"; then
    edge_changed=1
    cat "$work/candidate.conf" > "$active"
    reload_edge
fi
release_changed=1
install -m 0644 "$work/compose.yml" compose.yml
install -m 0600 "$work/release.env" .env
printf '%s\n' "Corgi release $release ready; edge backup $backup"
