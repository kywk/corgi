#!/usr/bin/env bash
# Check the local SDK sources without writing build products under sdks/.
set -euo pipefail
unset GOROOT CORGI_ENDPOINT CORGI_API_KEY
cd "$(dirname "$0")"
here=$PWD
root=$(cd ../.. && pwd)
out=$(mktemp -d "$here/.verify.XXXXXXXX")
trap 'rm -rf "$out"' EXIT
mkdir "$out/sdks"
ln -s "$root/contracts" "$out/contracts"
(cd "$root/sdks/go" && go build -o "$out/demo" "$here/main.go")

java_dir="$out/sdks/java"
mkdir "$java_dir"
cp -R "$root/sdks/java/"{pom.xml,src} "$java_dir/"
mvn -q -f "$java_dir/pom.xml" compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$out/cp"
classpath="$java_dir/target/classes:$(cat "$out/cp")"
javac -encoding UTF-8 -cp "$classpath" -d "$out" RegistrationDemo.java

node_dir="$out/sdks/node"
mkdir "$node_dir"
cp -R "$root/sdks/node/"{package*.json,tsconfig*.json,scripts,src} "$node_dir/"
mkdir -p "$out/examples/consumer-registration"
cp demo.mjs "$out/examples/consumer-registration/"
(cd "$node_dir" && npm ci --prefer-offline --ignore-scripts --no-audit --no-fund && npm run build)

check() {
    local file=$1 expected=$2
    "$out/demo" validate "$file" > "$out/go"
    java -cp "$out:$classpath" RegistrationDemo validate "$file" > "$out/java"
    node "$out/examples/consumer-registration/demo.mjs" validate "$file" > "$out/node"
    for lang in go java node; do
        if [[ $(cat "$out/$lang") != "$expected" ]]; then
            echo "$lang digest mismatch for $file" >&2
            exit 1
        fi
    done
    echo "Go / Java / Node.js OK $file $expected"
}
check "$here/corgi.yaml" sha256:f7ea2b636c3507efc6e252bb0596673c3d885fe7f0a2d69905a03716dbcc7fae
check "$root/integration/testdata/consumer-registration/export.json" sha256:cc1eb3be1689377648487183de2485126c377c4c2db4f12aff91873255935e60

# A binding without its revision must never resolve to the latest version.
printf '%s\n' '{"manifestVersion":"1.0","project":"accounting","agents":[{"name":"invoice-reviewer","bindingId":"bind_review"}]}' > "$out/unpinned.json"
reject() {
    if "$@" validate "$out/unpinned.json" > /dev/null 2>&1; then
        echo "unexpected acceptance of incomplete binding" >&2
        exit 1
    fi
}
reject "$out/demo"
reject java -cp "$out:$classpath" RegistrationDemo
reject node "$out/examples/consumer-registration/demo.mjs"
echo "Go / Java / Node.js rejected incomplete binding"
