#!/bin/sh
# Runs every pure Lua unit test with the OpenResty resty CLI. The lua
# directory is put on package.path so openvaas.edge.path resolves to
# ../lua/openvaas/edge/path.lua.
#
# Usage: OPENRESTY_RESTY=/path/to/resty ./run.sh

set -u
cd "$(dirname "$0")" || exit 1
RESTY=${OPENRESTY_RESTY:-resty}

status=0
for f in ./*_test.lua; do
    [ -f "$f" ] || continue
    out=$("$RESTY" -e 'package.path = "../lua/?.lua;./?.lua;" .. package.path' "$f" 2>&1)
    if [ $? -ne 0 ]; then
        status=1
        echo "$f: FAILED"
        printf '%s\n' "$out"
    else
        echo "$out"
    fi
done
exit $status
