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
  mkdir -p "$build/contracts" "$build/sdks/java" "$build/sdks/node"
  cp contracts/{consumer-manifest.schema.json,openapi-consumer-registration.json,openapi-v1.json} "$build/contracts/"
  cp -R sdks/java/{pom.xml,src} "$build/sdks/java/"
  mvn -q -f "$build/sdks/java/pom.xml" compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$build/cp"
  javac -cp "$build/sdks/java/target/classes:$(cat "$build/cp")" -d "$build/sdks/java/target/classes" "$src/Probe.java"
  cp -R sdks/node/{package.json,package-lock.json,scripts,src,tsconfig*.json} "$build/sdks/node/"
  cd "$build/sdks/node"
  npm ci --prefer-offline --ignore-scripts --no-audit --no-fund
  npm run build
  cp "$src/probe.mjs" .
)
if [[ ${1:-} == export ]]; then
  AT41_BUILD="$build" env -u GOROOT go test -tags at41 -count=1 -v ./integration -run '^TestSDKAvailabilityExport$'
  exit
fi
AT41_BUILD="$build" env -u GOROOT go test -tags at41 -count=1 -p 1 -v ./integration ./internal/gateway -run '^(TestWorkbenchAvailability|TestSDKRequirementTask|TestSDKAvailabilityReview|TestSDKAvailability|TestSDKAvailabilityExport|TestAT24InvokeWithoutDiscover)$'
