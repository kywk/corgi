#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")"; pwd)
repo=$(git -C "$here" rev-parse --show-toplevel)
sha=$(git -C "$repo" rev-parse HEAD)
release="lab-${sha:0:12}"
host=${LAB_SSH_HOST:-lab-masa-root}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/source" "$work/payload"
git -C "$repo" archive HEAD | tar -x -C "$work/source"
docker build --platform linux/amd64 --label "org.opencontainers.image.revision=$sha" \
  -t "corgi:$release" -f "$here/Dockerfile" "$work/source"
docker save --platform linux/amd64 "corgi:$release" | gzip -1 > "$work/payload/image.tar.gz"
cp "$here"/{compose.yml,install.sh,locations.conf} "$work/payload/"
(cd "$work/payload"; shasum -a 256 image.tar.gz compose.yml install.sh locations.conf > SHA256SUMS)
stage=$(ssh -o BatchMode=yes "$host" 'install -d -m 0750 /nfs/src/corgi && mktemp -d /nfs/src/corgi/.incoming.XXXXXXXX')
[[ $stage =~ ^/nfs/src/corgi/\.incoming\.[[:alnum:]]+$ ]]
scp -q -o BatchMode=yes "$work/payload/"* "$host:$stage/"
ssh -o BatchMode=yes "$host" "cd '$stage' && sha256sum -c SHA256SUMS && bash ./install.sh '$stage' '$release'"
ssh -o BatchMode=yes "$host" "rm -r -- '$stage'"
