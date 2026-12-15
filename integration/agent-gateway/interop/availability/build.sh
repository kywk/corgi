#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
sdk=$(cd ../../../../sdks && pwd)
out=${2:?absolute temporary directory required}
case "$1" in
go)
  cd go
  env -u GOROOT go build -o "$out/probe" .
  ;;
java)
  repo=${MAVEN_REPO_LOCAL:-$HOME/.m2/repository}/com/fasterxml/jackson
  cp=.
  for lib in core/jackson-{annotations,core,databind} datatype/jackson-datatype-jsr310; do
    cp="$cp:$repo/$lib/2.18.3/${lib##*/}-2.18.3.jar"
  done
  find "$sdk/java/src/main/java" -name '*.java' -print0 |
    xargs -0 javac --release 17 -encoding UTF-8 -cp "$cp" -d "$out" Probe.java
  printf '#!/usr/bin/env bash\nexec java -cp %q Probe\n' "$cp" > "$out/probe"
  ;;
node)
  cp -R "$sdk/node/src" "$sdk/node/package.json" "$sdk/node"/tsconfig.{base,esm}.json probe.mjs "$out/"
  cd "$out"
  if [[ -x "$sdk/node/node_modules/.bin/tsc" ]]; then
    ln -s "$sdk/node/node_modules" node_modules
  else
    npm install --offline --ignore-scripts --no-audit --no-fund --no-package-lock >&2
  fi
  node_modules/.bin/tsc -p tsconfig.esm.json >&2
  printf '#!/usr/bin/env bash\nexec node probe.mjs\n' > probe
  ;;
*) exit 2 ;;
esac
chmod +x "$out/probe"
