#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${GATEWAY_TEST_DATABASE_URL:?Set an isolated test database}"
unset GOROOT
src="$PWD/integration/sdk_availability"
build=$(mktemp -d "${TMPDIR:-/tmp}/corgi-at41.XXXXXXXX")
trap 'rm -rf "$build"' EXIT
(
  unset GATEWAY_TEST_DATABASE_URL
  (cd sdks/go && go build -o "$build/probe" "$src/probe.go")
  cp -R sdks/java/{pom.xml,src} "$build/"
  mvn -q -f "$build/pom.xml" compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$build/cp"
  javac -cp "$build/target/classes:$(cat "$build/cp")" -d "$build/target/classes" "$src/Probe.java"
  mkdir "$build/node"
  cp -R sdks/node/{package.json,src,tsconfig*.json} "$build/node/"
  cd "$build/node"
  npm install --prefer-offline --ignore-scripts --no-audit --no-fund --no-package-lock
  node_modules/.bin/tsc -p tsconfig.esm.json
  cp "$src/probe.mjs" .
)
AT41_BUILD="$build" go test -tags at41 -count=1 -p 1 -v ./integration ./internal/gateway -run '^(TestWorkbenchAvailability|TestSDKAvailability|TestAT24InvokeWithoutDiscover)$'
