#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${CORGI_ENDPOINT:?}" "${CORGI_API_KEY:?}" "${CORGI_PARENT:?}" "${CORGI_EXTERNAL_ID:?}"
mvn -q -f sdks/java/pom.xml compile dependency:build-classpath -Dmdep.outputFile=target/classpath
exec java -cp "sdks/java/target/classes:$(cat sdks/java/target/classpath)" examples/subproject/java/CreateSubproject.java
