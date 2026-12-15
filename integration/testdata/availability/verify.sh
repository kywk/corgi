#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
repo=${MAVEN_REPO_LOCAL:-$HOME/.m2/repository}
cp=
for jar in jackson-annotations jackson-core jackson-databind; do
  file="$repo/com/fasterxml/jackson/core/$jar/2.18.3/$jar-2.18.3.jar"
  if [[ ! -f "$file" ]]; then
    echo "Missing $file. Resolve sdks/java/pom.xml dependencies first." >&2
    exit 1
  fi
  cp="${cp:+$cp:}$file"
done
tmp=$(mktemp -d)
trap 'rm -f "$tmp/java.json" "$tmp/node.json"; rmdir "$tmp"' EXIT
java -cp "$cp" Read.java cases.json > "$tmp/java.json"
node read.mjs cases.json > "$tmp/node.json"
node --input-type=module - cases.json "$tmp/java.json" "$tmp/node.json" <<'JS'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
const [source,java,node] = process.argv.slice(2).map(file => JSON.parse(readFileSync(file,'utf8')))
assert.deepStrictEqual(java,source)
assert.deepStrictEqual(node,source)
console.log('AT-02 Java + Node round trip OK, steps =', source.steps.length)
JS
env -u GOROOT go test -count=1 -v replay_test.go
