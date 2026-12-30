#!/usr/bin/env bash
# 檢查 Go 實作的複雜度硬上限，門檻說明見 docs/guides/development.md。
# 用法：scripts/check-complexity.sh [目錄...]，預設檢查所有 Go 實作。
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ $# -gt 0 ]] || set -- cmd internal sdks/go
failed=0
echo "環狀複雜度上限 15："
go run github.com/fzipp/gocyclo/cmd/gocyclo@v0.6.0 -over 15 -ignore '_test\.go$' "$@" || failed=1
echo "認知複雜度上限 20："
go run github.com/uudashr/gocognit/cmd/gocognit@v1.3.0 -over 20 -ignore '_test\.go$' "$@" || failed=1
exit "$failed"
