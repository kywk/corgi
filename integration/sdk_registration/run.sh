#!/usr/bin/env bash
# Only synthetic fixtures may be passed to the probes. They print request bodies.
set -euo pipefail
cd "$(dirname "$0")/../.."
unset CR_TEST_ENDPOINT CR_TEST_KEY GATEWAY_TEST_DATABASE_URL GOROOT CORGI_API_KEY
src="$PWD/integration/sdk_registration"
data="$PWD/integration/testdata/consumer-registration"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
files=("$data"/{first.yaml,first.json,export.json,development.json})
(cd sdks/go && go run "$src/probe.go" "${files[@]}") > "$out/go"
mvn -q -f sdks/java/pom.xml compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$out/cp"
java -cp "sdks/java/target/classes:$(cat "$out/cp")" "$src/Probe.java" "${files[@]}" > "$out/java"
(cd sdks/node && npm run build)
node "$src/probe.mjs" "${files[@]}" > "$out/node"
python3 - "$out" "$data" <<'PY'
import json, sys
from decimal import Decimal
from pathlib import Path
out, data = map(Path,sys.argv[1:])
golden = json.loads((data/'cases.json').read_text())['manifests']
runs = {}
for language in ['go','java','node']:
    rows = [json.loads(line, parse_float=Decimal) for line in (out/language).read_text().splitlines()]
    if len(rows)!=4 or rows[0]!=rows[1]:
        raise SystemExit(f'{language}: YAML and JSON disagree')
    for name,(project,submission) in zip(['first.json','export.json','development.json'],rows[1:]):
        if project['manifestHash']!=golden[name]['hash'] or submission['manifestHash']!=project['manifestHash']:
            raise SystemExit(f'{language}: digest mismatch for {name}')
        if any('content' in r or 'file' in r for r in project['resources']):
            raise SystemExit(f'{language}: body or file in handshake')
        if any('content' not in r or 'file' in r for r in submission['resources']):
            raise SystemExit(f'{language}: incomplete submission')
    runs[language]=rows
if not runs['go']==runs['java']==runs['node']:
    for i in range(4):
        for j in range(2):
            for k in set().union(*(v[i][j] for v in runs.values())):
                if len({str(v[i][j].get(k)) for v in runs.values()})>1:
                    print(f'check fixture {i}, projection {j}, field {k}')
    raise SystemExit('SDK wire mismatch')
print('Go, Java, Node.js agree on 4 fixtures × 2 request projections')
PY
