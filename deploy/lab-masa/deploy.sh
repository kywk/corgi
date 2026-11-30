#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel)
sha=$(git -C "$repo" rev-parse HEAD)
release="lab-${sha:0:12}"
host=${LAB_SSH_HOST:-lab-masa-root}
work=$(mktemp -d)
stage=
cleanup() {
    local status=$? cleanup_status=0
    trap '' HUP INT PIPE TERM
    rm -rf -- "$work" || cleanup_status=1
    if [[ -n $stage ]] && ! ssh -o BatchMode=yes "$host" "rm -rf -- '$stage'"; then
        printf 'Could not remove the remote staging directory %s\n' "$stage" >&2
        cleanup_status=1
    fi
    if ((status == 0)); then status=$cleanup_status; fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir "$work/source" "$work/payload"
git -C "$repo" archive "$sha" | tar -x -C "$work/source"
archived="$work/source/deploy/lab-masa"
docker build --platform linux/amd64 --label "org.opencontainers.image.revision=$sha" \
  -t "corgi:$release" -f "$archived/Dockerfile" "$work/source"
docker save --platform linux/amd64 "corgi:$release" | gzip -1 > "$work/payload/image.tar.gz"
payload=(compose.yml install.sh locations.conf render_admin_config.py)
(cd "$archived" && cp "${payload[@]}" "$work/payload/")
(cd "$work/payload" && shasum -a 256 image.tar.gz "${payload[@]}" > SHA256SUMS)
incoming=$(ssh -o BatchMode=yes "$host" 'install -d -m 0750 /nfs/src/corgi && mktemp -d /nfs/src/corgi/.incoming.XXXXXXXX')
[[ $incoming =~ ^/nfs/src/corgi/\.incoming\.[[:alnum:]]+$ ]]
stage=$incoming
scp -q -o BatchMode=yes "$work/payload/"* "$host:$stage/"
ssh -o BatchMode=yes "$host" "cd '$stage' && sha256sum -c SHA256SUMS && bash ./install.sh '$stage' '$release'"
