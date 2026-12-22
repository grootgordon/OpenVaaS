#!/bin/sh
# Replay the whole test suite against a real, locally started MinIO server
# (M0 / DESIGN-PLATFORM.md 5.3: the S3 protocol fake proves nothing about a
# real deployment).
#
#   scripts/test-minio.sh            # runs `go test -p 1 ./...`
#   scripts/test-minio.sh ./pkg/...  # custom package list
#
# Requirements: minio in PATH (or MINIO_BIN), go.
# The server uses a scratch data directory and is wiped afterwards, so every
# run starts from an empty store (tests assert exact listing counts).
set -eu

MINIO_BIN="${MINIO_BIN:-minio}"
PORT="${OPENVAAS_TEST_MINIO_PORT:-9900}"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-minio.XXXXXX")"
LOG="$DATA/minio.log"
AK="${OPENVAAS_TEST_S3_ACCESS_KEY:-minioadmin}"
SK="${OPENVAAS_TEST_S3_SECRET_KEY:-minioadmin}"

cleanup() {
    [ -n "${MINIO_PID:-}" ] && kill "$MINIO_PID" 2>/dev/null || true
    rm -rf "$DATA"
}
trap cleanup EXIT INT TERM

echo "starting minio on 127.0.0.1:$PORT (data $DATA)"
# Supply the same pair to both the old and current MinIO environment names.
MINIO_ACCESS_KEY="$AK" MINIO_SECRET_KEY="$SK" MINIO_ROOT_USER="$AK" MINIO_ROOT_PASSWORD="$SK" \
    "$MINIO_BIN" server "$DATA/data" --address "127.0.0.1:$PORT" >"$LOG" 2>&1 &
MINIO_PID=$!

# Wait for readiness: the console port answers /minio/health/live.
i=0
while [ "$i" -lt 50 ]; do
    if curl -sf -o /dev/null "http://127.0.0.1:$PORT/minio/health/live"; then
        break
    fi
    if ! kill -0 "$MINIO_PID" 2>/dev/null; then
        echo "minio exited early. Check the binary and availability of port $PORT." >&2
        exit 1
    fi
    i=$((i + 1))
    sleep 0.2
done
if ! kill -0 "$MINIO_PID" 2>/dev/null || ! curl -sf -o /dev/null "http://127.0.0.1:$PORT/minio/health/live"; then
    echo "minio did not become ready on port $PORT" >&2
    exit 1
fi
echo "minio is ready"

# Packages run sequentially (-p 1): several test packages share fixed bucket
# names (mps-1001, ovod-1001) and a real server keeps bucket state across
# packages, unlike the per-test filesystem roots.
OPENVAAS_TEST_S3_ENDPOINT="127.0.0.1:$PORT" \
OPENVAAS_TEST_S3_ACCESS_KEY="$AK" \
OPENVAAS_TEST_S3_SECRET_KEY="$SK" \
    go test -p 1 -count=1 "$@"
