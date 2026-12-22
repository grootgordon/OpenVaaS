#!/bin/sh
# Replay the whole test suite against a real Redis server (M1.3: the queue
# dispatch tests need one; without OPENVAAS_TEST_REDIS_ADDR they skip).
#
#   scripts/test-redis.sh            # starts a scratch redis-server, runs `go test ./...`
#   scripts/test-redis.sh ./internal/mps/ -run TestQueue -v
#   OPENVAAS_TEST_REDIS_ADDR=127.0.0.1:6379 scripts/test-redis.sh   # use an existing server
#
# Requirements: redis-server in PATH (or REDIS_SERVER_BIN). The scratch
# server keeps no data (no RDB, no AOF): the database is the only source of
# truth for job state, so losing the queue is a tested scenario, not an
# accident.
set -eu

if [ -n "${OPENVAAS_TEST_REDIS_ADDR:-}" ]; then
    echo "using the server from OPENVAAS_TEST_REDIS_ADDR"
    go test -p 1 -count=1 "$@"
    exit $?
fi

REDIS_SERVER_BIN="${REDIS_SERVER_BIN:-redis-server}"
PORT="${OPENVAAS_TEST_REDIS_PORT:-6390}"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-redis.XXXXXX")"
LOG="$DATA/redis.log"

cleanup() {
    [ -n "${REDIS_PID:-}" ] && kill "$REDIS_PID" 2>/dev/null || true
    rm -rf "$DATA"
}
trap cleanup EXIT INT TERM

if ! command -v "$REDIS_SERVER_BIN" >/dev/null 2>&1; then
    echo "redis-server not found (set REDIS_SERVER_BIN or OPENVAAS_TEST_REDIS_ADDR)" >&2
    exit 1
fi

echo "starting redis-server on 127.0.0.1:$PORT (no persistence, data $DATA)"
"$REDIS_SERVER_BIN" --port "$PORT" --bind 127.0.0.1 --save '' --appendonly no \
    --dir "$DATA" --logfile "$LOG" &
REDIS_PID=$!

ready=0
i=0
while [ "$i" -lt 50 ]; do
    if command -v redis-cli >/dev/null 2>&1; then
        if redis-cli -h 127.0.0.1 -p "$PORT" ping 2>/dev/null | grep -q PONG; then
            ready=1
            break
        fi
    else
        # No client to probe with: give the server a moment to bind.
        sleep 1
        ready=1
        break
    fi
    if ! kill -0 "$REDIS_PID" 2>/dev/null; then
        echo "redis-server exited early:" >&2
        cat "$LOG" >&2 || true
        exit 1
    fi
    i=$((i + 1))
    sleep 0.2
done
if [ "$ready" != 1 ]; then
    echo "redis-server did not become ready:" >&2
    cat "$LOG" >&2 || true
    exit 1
fi
echo "redis-server is ready"

# Every test uses its own key prefix, so parallel packages would be safe;
# -p 1 keeps the output readable and the load low.
OPENVAAS_TEST_REDIS_ADDR="127.0.0.1:$PORT" \
    go test -p 1 -count=1 "$@"
