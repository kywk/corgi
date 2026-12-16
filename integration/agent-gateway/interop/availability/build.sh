#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
sdk=$(cd ../../../../sdks && pwd)
out=${2:?absolute temporary directory required}
case "$1" in
go)
  src="$PWD/testdata/main.go"
  cd "$sdk/go"
  env -u GOROOT go build -o "$out/probe" "$src"
  ;;
java)
  mkdir -p "$out/sdks/java"
  cp -R "$sdk/java"/{pom.xml,src} "$out/sdks/java/"
  ln -s "$sdk/../contracts" "$out/contracts"
  mvn -q -f "$out/sdks/java/pom.xml" compile dependency:build-classpath \
    -DincludeScope=runtime -Dmdep.outputFile="$out/cp"
  cp="sdks/java/target/classes:$(cat "$out/cp")"
  javac --release 17 -cp "$out/$cp" -d "$out" Probe.java
  printf '#!/usr/bin/env bash\nexec java -cp .:%q Probe "$@"\n' "$cp" > "$out/probe"
  ;;
node)
  mkdir -p "$out/sdks/node"
  cp -R "$sdk/node"/{src,scripts,package*.json,tsconfig*.json} probe.mjs "$out/sdks/node/"
  ln -s "$sdk/../contracts" "$out/contracts"
  cd "$out/sdks/node"
  if [[ -x "$sdk/node/node_modules/.bin/tsc" ]]; then
    ln -s "$sdk/node/node_modules" node_modules
  else
    npm ci --offline --ignore-scripts --no-audit --no-fund
  fi
  npm run build
  printf '#!/usr/bin/env bash\nexec node sdks/node/probe.mjs "$@"\n' > "$out/probe"
  ;;
*) exit 2 ;;
esac
chmod +x "$out/probe"
