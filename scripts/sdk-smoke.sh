#!/bin/sh
# SDK smoke test (D5): start an all-in-one OpenVaaS, then drive it with
# every SDK that is available on this machine. Each SDK submits a job,
# queries it, and receives the signed completion callback, which it
# verifies with its own callback verification function.
#
#   TMPDIR=/tmp scripts/sdk-smoke.sh  # keep OpenResty socket paths short on macOS
#   scripts/sdk-smoke.sh go python  # only the named ones
#
# Requirements: Go, FFmpeg, ffprobe, curl and OpenResty (make openresty).
# Optional: python3, node 22.6+ (TypeScript is run
# with type stripping), javac 11+ (the Java SDK is compiled with javac, no
# build tool needed).
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-sdk-smoke.XXXXXX")"
MPS_PORT="${OPENVAAS_SMOKE_MPS_PORT:-18090}"
VOD_PORT="${OPENVAAS_SMOKE_VOD_PORT:-18080}"
EDGE_PORT="${OPENVAAS_SMOKE_EDGE_PORT:-18082}"

cleanup() {
    [ -n "${SERVER_PID:-}" ] && kill "$SERVER_PID" 2>/dev/null || true
    [ -z "${SERVER_PID:-}" ] || wait "$SERVER_PID" 2>/dev/null || true
    rm -rf "$DATA"
}
trap cleanup EXIT INT TERM

echo "==> building the all-in-one server"
(cd "$ROOT" && go build -o "$DATA/openvaas" ./cmd/openvaas)

echo "==> starting it (data $DATA)"
"$DATA/openvaas" serve --data "$DATA/data" \
    --vod-listen "127.0.0.1:$VOD_PORT" --mps-listen "127.0.0.1:$MPS_PORT" --edge-listen "127.0.0.1:$EDGE_PORT" \
    >"$DATA/server.log" 2>&1 &
SERVER_PID=$!

i=0
while [ "$i" -lt 100 ]; do
    if curl -sf -o /dev/null "http://127.0.0.1:$MPS_PORT/healthz"; then
        break
    fi
    if ! kill -0 "$SERVER_PID" 2>/dev/null; then
        echo "the server exited early:" >&2
        cat "$DATA/server.log" >&2
        exit 1
    fi
    i=$((i + 1))
    sleep 0.2
done
curl -sf -o /dev/null "http://127.0.0.1:$MPS_PORT/healthz" || { echo "MPS did not become healthy" >&2; cat "$DATA/server.log" >&2; exit 1; }

# The demo tenant's bucket lives in the local filesystem store: one
# directory per bucket, the key is the path below it.
echo "==> generating a sample into the demo bucket"
mkdir -p "$DATA/data/objects/mps-1001/input"
ffmpeg -y -hide_banner -loglevel error \
    -f lavfi -i testsrc=size=320x240:rate=15:duration=2 \
    -f lavfi -i sine=frequency=440:duration=2 \
    -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest \
    "$DATA/data/objects/mps-1001/input/sample.mp4"

OPENVAAS_MPS_ENDPOINT="http://127.0.0.1:$MPS_PORT"
OPENVAAS_ACCESS_KEY_ID=openvaas-demo
OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
OPENVAAS_SMOKE_BUCKET="mps-1001"
OPENVAAS_SMOKE_OBJECT="input/sample.mp4"
OPENVAAS_VOD_ENDPOINT="http://127.0.0.1:$VOD_PORT"
# Fresh local-only credentials. Exercise both endpoints of the shared account API.
export OPENVAAS_SMOKE_VIDEO="$DATA/data/objects/mps-1001/input/sample.mp4"
export OPENVAAS_SMOKE_ADMIN_ID=openvaas-root
export OPENVAAS_SMOKE_ADMIN_SECRET=openvaas-root-secret
export OPENVAAS_VOD_ENDPOINT OPENVAAS_MPS_ENDPOINT OPENVAAS_ACCESS_KEY_ID OPENVAAS_ACCESS_KEY_SECRET OPENVAAS_SMOKE_BUCKET OPENVAAS_SMOKE_OBJECT

curl -fsS --retry 10 --retry-connrefused --retry-delay 1 -o /dev/null "$OPENVAAS_VOD_ENDPOINT/healthz"

if [ "$#" -eq 0 ]; then
    set -- go python typescript java
fi

failed=0
ran=0
for sdk in "$@"; do
    case "$sdk" in
    go)
        echo "==> go"
        (cd "$ROOT/sdk/go" && go test ./... && go run ./cmd/smoke) || failed=$((failed + 1))
        ran=$((ran + 1))
        ;;
    python)
        if command -v python3 >/dev/null 2>&1; then
            echo "==> python"
            (cd "$ROOT/sdk/python" && python3 -m unittest -q test_core && python3 smoke.py) || failed=$((failed + 1))
            ran=$((ran + 1))
        else
            echo "==> python: skipped (python3 not found)"
        fi
        ;;
    typescript)
        if command -v node >/dev/null 2>&1; then
            echo "==> typescript"
            (cd "$ROOT/sdk/typescript" && node --experimental-strip-types smoke.ts) || failed=$((failed + 1))
            ran=$((ran + 1))
        else
            echo "==> typescript: skipped (node not found)"
        fi
        ;;
    java)
        if command -v javac >/dev/null 2>&1; then
            echo "==> java"
            (cd "$ROOT/sdk/java" && mkdir -p "$DATA/classes" &&
                javac -d "$DATA/classes" $(find src -name '*.java') &&
                java -cp "$DATA/classes" com.openvaas.smoke.Smoke) || failed=$((failed + 1))
            ran=$((ran + 1))
        else
            echo "==> java: skipped (javac not found)"
        fi
        ;;
    *)
        echo "unknown SDK: $sdk" >&2
        exit 2
        ;;
    esac
done

echo "==> $((ran - failed))/$ran SDK smoke tests passed"
[ "$failed" -eq 0 ] && [ "$ran" -gt 0 ]
