#!/usr/bin/env bash
# Verify installable SDKs in a temporary consumer, without Gateway credentials.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd -P)
cd "$root"
work=$(mktemp -d "${TMPDIR:-/tmp}/corgi-consumer.XXXXXXXX")
work=$(cd "$work" && pwd -P)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
cmp contracts/consumer-manifest.schema.json sdks/go/consumer-manifest.schema.json
(
  cd "$work"
  go mod init example.invalid/downstream
  go mod edit -require=github.com/whippet/corgi/sdks/go@v0.0.0 \
    -replace="github.com/whippet/corgi/sdks/go=$root/sdks/go"
  cat > main.go <<'GO'
package main

import (
    corgi "github.com/whippet/corgi/sdks/go"
    "github.com/whippet/corgi/sdks/go/admin"
)

func main() {
    _ = corgi.NewSubprojectClient
    _ = (*admin.Client).GetTaskBudget
    _ = (*admin.Client).PutTaskBudget
}
GO
  go build -mod=mod .
)

mvn -q -f sdks/java/pom.xml -DskipTests package dependency:build-classpath \
  -DincludeScope=runtime "-Dmdep.outputFile=$work/classpath"
(
  cd "$work"
  cp="$root/sdks/java/target/corgi-sdk-0.1.0-SNAPSHOT.jar:$(cat classpath)"
  cat > Consumer.java <<'JAVA'
import com.whippet.corgi.sdk.Subproject;
import com.whippet.corgi.sdk.admin.CorgiAdminClient;
class Consumer {
    public static void main(String[] args) throws Exception {
        try (var schema = Subproject.class.getResourceAsStream("consumer-manifest.schema.json")) {
            if (schema == null || schema.read() == -1) throw new AssertionError("Missing manifest schema");
        }
        var admin = CorgiAdminClient.class;
        admin.getMethod("getTaskBudget", String.class, CorgiAdminClient.TaskBudgetQuery.class);
        admin.getMethod("putTaskBudget", String.class, CorgiAdminClient.PutTaskBudgetRequest.class);
    }
}
JAVA
  java -cp "$cp" Consumer.java
)

# Build against the same checkout as the Go and Java packages.
CORGI_CONTRACTS_DIR="$root/contracts" npm run build --prefix sdks/node
(
  cd sdks/node
  npm pack --silent --pack-destination "$work"
)
(
  cd "$work"
  printf '%s\n' '{"private":true,"name":"consumer-smoke"}' > package.json
  npm install --ignore-scripts --no-audit --no-fund ./whippet-corgi-sdk-*.tgz
  cat > consumer.mts <<'TS'
import { Corgi } from "@whippet/corgi-sdk";
import { CorgiAdminClient, type TaskBudgetQuery, type TaskBudget } from "@whippet/corgi-sdk/admin";
const query: TaskBudgetQuery = { scope: "workspace", subject_id: "demo", period: "day", currency: "TWD" };
declare const admin: CorgiAdminClient;
const report: Promise<TaskBudget> = admin.getTaskBudget("demo", query);
void Corgi.connect;
TS
  cp consumer.mts consumer.cts
  "$root/sdks/node/node_modules/.bin/tsc" --noEmit --strict --target es2022 --module nodenext consumer.mts consumer.cts
  node --input-type=module <<'JS'
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
for (const load of [require, name => import(name)]) {
  const { Corgi } = await load('@whippet/corgi-sdk');
  const { CorgiAdminClient } = await load('@whippet/corgi-sdk/admin');
  assert.equal(typeof Corgi.connect, 'function');
  assert.equal(typeof CorgiAdminClient.prototype.getTaskBudget, 'function');
  assert.equal(typeof CorgiAdminClient.prototype.putTaskBudget, 'function');
}
JS
)
echo 'Consumer SDK smoke checks passed'
