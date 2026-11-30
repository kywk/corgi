# Loaded by run.sh to use its unique Compose project and teardown.
run_ea4() {
  local base runner_pid fault_at source_pg_id
  base=$(git rev-parse 'ecbd571^{commit}')
  scratch=$(mktemp -d "${TMPDIR:-/tmp}/corgi-ea4.XXXXXX")
  export EA4_LEGACY_SOURCE="$scratch/source"
  mkdir -- "$EA4_LEGACY_SOURCE"
  git -C "$root" archive "$base" -- go.mod go.sum gateway.go cmd/gateway internal/gateway runtime |
    tar -x -C "$EA4_LEGACY_SOURCE"

  export EA4_SECOND_IMAGE="$project-legacy"
  images+=("$EA4_SECOND_IMAGE")
  compose+=(--file ea4.compose.yml)
  "${compose[@]}" build legacy-image runner >&2
  started=true
  "${compose[@]}" up --detach --wait --wait-timeout 60 --no-build gateway-1 gateway-2 provider >&2

  "${compose[@]}" run --rm -T --no-deps -e EA4_MODE=upgrade -e "EA4_FROM_REVISION=$base" \
    -e BASELINE_INSTANCES=2 -e "BASELINE_REVISION=$revision" -e "BASELINE_DIRTY=$dirty" runner "$@" \
    </dev/null >"$reports/upgrade.json" 2>"$reports/upgrade.log" &
  runner_pid=$!
  until grep -Fxq EA4_GATEWAY_2_DRAINED "$reports/upgrade.log"; do
    if ! kill -0 "$runner_pid" 2>/dev/null; then
      wait "$runner_pid" || true
      echo "Upgrade runner exited before draining. See $reports/upgrade.log" >&2
      return 1
    fi
    sleep .1
  done
  "${compose[@]}" stop gateway-2 >&2
  # Leave one full second of single-instance service visible to both producers.
  sleep 1
  EA4_SECOND_IMAGE="$image"
  "${compose[@]}" up --detach --no-deps --no-build --force-recreate gateway-2 >&2
  if ! wait "$runner_pid"; then
    echo "Upgrade runner failed. See $reports/upgrade.json and $reports/upgrade.log" >&2
    return 1
  fi

  source_pg_id=$("${compose[@]}" exec -T postgres psql -XAtq -v ON_ERROR_STOP=1 -U baseline -d baseline \
    -c 'SELECT system_identifier FROM pg_control_system()')
  "${compose[@]}" exec -T postgres pg_dump -U baseline -d baseline --format=custom --no-owner --no-privileges \
    >"$scratch/baseline.dump"
  fault_at=$("${compose[@]}" run --rm -T --no-deps -e EA4_MODE=fault runner)
  "${compose[@]}" stop gateway-1 gateway-2 postgres >&2
  "${compose[@]}" up --detach --wait --wait-timeout 60 --no-build postgres-restore >&2
  "${compose[@]}" exec -T postgres-restore pg_restore --exit-on-error --single-transaction \
    --no-owner --no-privileges -U baseline -d baseline <"$scratch/baseline.dump"
  "${compose[@]}" up --detach --no-build gateway-restore >&2
  "${compose[@]}" run --rm -T --no-deps -e "EA4_FAULT_AT=$fault_at" -e "EA4_SOURCE_PG_ID=$source_pg_id" \
    restore-runner >"$reports/restore.json"
  echo "EA4 reports: $reports" >&2
}
