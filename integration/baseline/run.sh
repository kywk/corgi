#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo 'Usage: integration/baseline/run.sh {1|2} [-duration 30s] [-large-rate 40] [-small-rate 2] [-workers 8] [-work-time 300ms] [-drain-timeout 60s]'
  echo '       integration/baseline/run.sh ea4 NEW_REPORT_DIRECTORY [the same load flags]'
}

rehearsal=false
case "${1:-}" in
  -h|--help) usage; exit 0 ;;
  1|2) instances=$1; shift ;;
  ea4)
    if (( $# < 2 )) || [[ -z "$2" || "$2" == -* ]]; then usage >&2; exit 2; fi
    rehearsal=true
    instances=2
    mkdir -- "$2"
    reports=$(cd -- "$2" && pwd)
    shift 2
    ;;
  *) usage >&2; exit 2 ;;
esac

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
revision=$(git rev-parse HEAD)
root=$(git rev-parse --show-toplevel)
status=$(GIT_OPTIONAL_LOCKS=0 git -C "$root" status --porcelain -- . ':(exclude)pm-progress.json')
dirty=false
if [[ -n "$status" ]]; then dirty=true; fi

project="corgi-baseline-$(date -u +%s)-$$-$RANDOM-$RANDOM"
image="$project-baseline"
images=("$image")
compose=(docker compose --env-file /dev/null --file compose.yml --project-name "$project")
gateways=(gateway-1)
if [[ "$instances" == 2 ]]; then gateways+=(gateway-2); fi

started=false
scratch=""
cleanup() {
  local status=$?
  trap - EXIT
  if [[ "$started" == true ]]; then
    if (( status != 0 )); then
      "${compose[@]}" logs --tail 20 >&2 || true
    fi
    "${compose[@]}" down --volumes --remove-orphans >&2 || status=1
  fi
  local tag
  for tag in "${images[@]}"; do
    if docker image inspect "$tag" >/dev/null 2>&1; then
      docker image rm "$tag" >&2 || status=1
    fi
  done
  if [[ -n "$scratch" ]]; then rm -rf -- "$scratch"; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

echo "Capacity baseline Compose project: $project" >&2
if [[ "$rehearsal" == true ]]; then
  # shellcheck source=ea4.sh
  source ./ea4.sh
  run_ea4 "$@"
  exit
fi
"${compose[@]}" build gateway-1 >&2
started=true
"${compose[@]}" up --detach --wait --wait-timeout 60 --no-build "${gateways[@]}" >&2
"${compose[@]}" run --rm -T --no-deps -e "BASELINE_INSTANCES=$instances" \
  -e "BASELINE_REVISION=$revision" -e "BASELINE_DIRTY=$dirty" runner "$@"
