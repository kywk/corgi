#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
unset GOROOT GATEWAY_TEST_DATABASE_URL
src="$PWD/integration/sdk_registration"
file="${CR_TEST_FILE:-$PWD/integration/testdata/consumer-registration/first.yaml}"
case "$1" in
  go) cd sdks/go && go run "$src/probe.go" "$file" ;;
  java)
    out=$(mktemp -d)
    trap 'rm -rf "$out"' EXIT
    mvn -q -f sdks/java/pom.xml compile dependency:build-classpath -DincludeScope=runtime -Dmdep.outputFile="$out/cp"
    keytool -importcert -noprompt -file "$SSL_CERT_FILE" -keystore "$out/ca" -storepass changeit
    java -Djavax.net.ssl.trustStore="$out/ca" -Djavax.net.ssl.trustStorePassword=changeit -cp "sdks/java/target/classes:$(cat "$out/cp")" "$src/Probe.java" "$file" ;;
  node) (cd sdks/node && npm run build) && node "$src/probe.mjs" "$file" ;;
  *) exit 2 ;;
esac
