#!/bin/sh
set -eu

if [ "$#" -ne 3 ] || [ ! -x "$1" ] || [ ! -r "$2" ] || [ ! -r "$3" ]; then
    printf '%s\n' invalid_configuration >&2
    exit 1
fi

# Load deployment-owned shell assignments in the MCP child only.
set -a
. "$3" >/dev/null 2>&1
set +a
exec "$1" -config "$2"
