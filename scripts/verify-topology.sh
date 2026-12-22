#!/bin/sh
# Verifies the compose topology on a host without a container runtime: the
# same services, the same deploy/config/*.yaml and the same OPENVAAS_*
# variables as deploy/docker-compose.yaml, started as local processes
# against a real MySQL, Redis and MinIO. It drives upload -> transcode ->
# callback -> playback through the edge node.
#
# What this covers: the configuration files, the environment contract, the
# wiring between MPS, its workers, VOD and the edge, on real MySQL, Redis
# and MinIO. What it does not cover: the container images, healthchecks
# and compose itself (that needs a host with Docker or Podman).
#
# Requirements: mysqld and mysql in PATH (or MYSQLD_BIN), redis-server,
# minio, ffmpeg, go.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-topology.XXXXXX")"
MPS_PORT=18090
VOD_PORT=18080
EDGE_PORT=18082
WORKER_PORT=18091
WORKER_B_PORT=18092
MYSQL_PORT=13306
REDIS_PORT=16379
MINIO_PORT=19000
PIDS=""
# Relocated builds (conda-forge, tarballs) cannot find their share
# directory on their own: MYSQLD_BASEDIR=/path/to/mysql is passed through.
MYSQLD_ARGS=""
if [ -n "${MYSQLD_BASEDIR:-}" ]; then
    MYSQLD_ARGS="--basedir=$MYSQLD_BASEDIR --lc-messages-dir=$MYSQLD_BASEDIR/share/mysql"
fi

# alive reports whether a process still runs (a zombie does not count).
alive() {
    state="$(ps -o stat= -p "$1" 2>/dev/null)" || return 1
    case "$state" in
        Z*) return 1 ;;
    esac
    return 0
}

# stop ends a background process and waits until it is gone. Waiting
# matters: a mysqld whose data directory disappears while it is shutting
# down never finishes — InnoDB retries the shutdown checkpoint forever.
stop() {
    kill "$1" 2>/dev/null || true
    i=0
    while alive "$1" && [ "$i" -lt 300 ]; do
        i=$((i + 1))
        sleep 0.1
    done
    if alive "$1"; then
        echo "process $1 did not stop; killing it" >&2
        kill -9 "$1" 2>/dev/null || true
        sleep 1
    fi
}

cleanup() {
    for pid in $PIDS; do
        stop "$pid"
    done
    rm -rf "$DATA"
}
trap cleanup EXIT INT TERM

fail() {
    echo "FAIL: $*" >&2
    for f in "$DATA"/*.log; do
        [ -f "$f" ] && { echo "--- $f" >&2; tail -20 "$f" >&2; }
    done
    exit 1
}

echo "==> building"
(cd "$ROOT" && go build -o "$DATA/bin/" ./cmd/openmps ./cmd/openmps-worker ./cmd/openvod ./cmd/openvaas-edge ./cmd/ovaas)

echo "==> starting MySQL, Redis and MinIO"
# A server left on the port would answer the readiness probe below and
# the run would silently use it instead of the scratch server.
if mysql --no-defaults -h 127.0.0.1 -P "$MYSQL_PORT" -u root -e "SELECT 1" >/dev/null 2>&1; then
    fail "a MySQL server already listens on 127.0.0.1:$MYSQL_PORT"
fi
mkdir -p "$DATA/mysql/data"
"${MYSQLD_BIN:-mysqld}" --no-defaults $MYSQLD_ARGS --initialize-insecure --datadir="$DATA/mysql/data" >/dev/null 2>&1 || fail "mysqld --initialize-insecure"
# --mysqlx=0: the X protocol port (33060) is the same for every instance
# on the host, so two servers side by side would fight over it.
"${MYSQLD_BIN:-mysqld}" --no-defaults $MYSQLD_ARGS --datadir="$DATA/mysql/data" --bind-address=127.0.0.1 \
    --port="$MYSQL_PORT" --socket="$DATA/mysql.sock" --mysqlx=0 --log-error="$DATA/mysqld.log" &
PIDS="$PIDS $!"
i=0
until mysql --no-defaults -h 127.0.0.1 -P "$MYSQL_PORT" -u root -e "CREATE DATABASE openvaas" >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "MySQL did not become ready"
    sleep 0.3
done
redis-server --port "$REDIS_PORT" --bind 127.0.0.1 --save '' --appendonly no --dir "$DATA" >"$DATA/redis.log" 2>&1 &
PIDS="$PIDS $!"
MINIO_ROOT_USER=minioadmin MINIO_ROOT_PASSWORD=minioadmin \
    minio server "$DATA/minio" --address "127.0.0.1:$MINIO_PORT" >"$DATA/minio.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$MINIO_PORT/minio/health/live"; do
    i=$((i + 1))
    [ "$i" -gt 50 ] && fail "MinIO did not become ready"
    sleep 0.2
done

# The compose environment (deploy/docker-compose.yaml + deploy/.env.example):
# the same variable names and the same defaults, with the endpoints pointing
# at the local processes instead of the container hostnames.
OPENVAAS_ROOT_AK="${OPENVAAS_ROOT_AK:-openvaas-root}"
OPENMPS_SERVICE_AK="${OPENMPS_SERVICE_AK:-openmps-service}"
OPENVAAS_DEMO_AK="${OPENVAAS_DEMO_AK:-openvaas-demo}"
OPENVOD_CNAME_SUFFIX="${OPENVOD_CNAME_SUFFIX:-openvod.local}"
OPENVAAS_S3_ENDPOINT="127.0.0.1:$MINIO_PORT"
OPENVAAS_S3_ACCESS_KEY=minioadmin
OPENVAAS_S3_SECRET_KEY=minioadmin
OPENVAAS_DB_DRIVER=mysql
OPENVAAS_MYSQL_DSN="root@tcp(127.0.0.1:$MYSQL_PORT)/openvaas"
OPENVAAS_DISPATCH_MODE=queue
OPENVAAS_REDIS_ADDR="127.0.0.1:$REDIS_PORT"
OPENVAAS_MASTER_KEY="MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
OPENVAAS_ROOT_SK="topology-root-secret"
OPENMPS_SERVICE_SK="topology-service-secret"
OPENVAAS_DEMO_SK="topology-demo-secret"
OPENVAAS_INTERNAL_TOKEN="topology-internal-token"
OPENMPS_CALLBACK_SECRET="topology-callback-secret"
OPENVAAS_WORKER_LISTEN="127.0.0.1:$WORKER_PORT"
OPENVOD_PUBLIC_ENDPOINT="http://127.0.0.1:$VOD_PORT"
OPENVOD_PLAYBACK_PORT="$EDGE_PORT"
# The CLI side of the same contract: the demo access key against VOD.
OPENVAAS_ACCESS_KEY_ID="$OPENVAAS_DEMO_AK"
OPENVAAS_ACCESS_KEY_SECRET="$OPENVAAS_DEMO_SK"
OPENVAAS_ENDPOINT="http://127.0.0.1:$VOD_PORT"
export OPENVAAS_S3_ENDPOINT OPENVAAS_S3_ACCESS_KEY OPENVAAS_S3_SECRET_KEY OPENVAAS_DB_DRIVER OPENVAAS_MYSQL_DSN \
    OPENVAAS_DISPATCH_MODE OPENVAAS_REDIS_ADDR OPENVAAS_MASTER_KEY \
    OPENVAAS_ROOT_AK OPENVAAS_ROOT_SK OPENMPS_SERVICE_AK OPENMPS_SERVICE_SK OPENVAAS_DEMO_AK OPENVAAS_DEMO_SK \
    OPENVAAS_INTERNAL_TOKEN OPENMPS_CALLBACK_SECRET OPENVAAS_WORKER_LISTEN \
    OPENVOD_PUBLIC_ENDPOINT OPENVOD_PLAYBACK_PORT OPENVOD_CNAME_SUFFIX \
    OPENVAAS_ACCESS_KEY_ID OPENVAAS_ACCESS_KEY_SECRET OPENVAAS_ENDPOINT

# The container configurations, with the container hostnames and the
# container ports rewritten for local processes.
mkdir -p "$DATA/config" "$DATA/work" "$DATA/cache"
sed -e "s#listen: \":8090\"#listen: \":$MPS_PORT\"#" -e "s#/var/lib/openvaas/work#$DATA/work#" \
    "$ROOT/deploy/config/mps.yaml" >"$DATA/config/mps.yaml"
sed -e "s#listen: \":8080\"#listen: \":$VOD_PORT\"#" \
    -e "s#http://mps:8090#http://127.0.0.1:$MPS_PORT#g" \
    -e "s#http://vod:8080#http://127.0.0.1:$VOD_PORT#g" \
    "$ROOT/deploy/config/vod.yaml" >"$DATA/config/vod.yaml"
sed -e "s#listen: \":8080\"#listen: \":$EDGE_PORT\"#" \
    -e "s#http://vod:8080#http://127.0.0.1:$VOD_PORT#g" \
    -e "s#/var/lib/openvaas/cache#$DATA/cache#" \
    "$ROOT/deploy/config/edge.yaml" >"$DATA/config/edge.yaml"
grep -q "127.0.0.1:$MPS_PORT" "$DATA/config/vod.yaml" || fail "vod.yaml: the MPS endpoint was not rewritten"
grep -q "127.0.0.1:$VOD_PORT" "$DATA/config/vod.yaml" || fail "vod.yaml: the callback URL was not rewritten"
grep -q "127.0.0.1:$VOD_PORT" "$DATA/config/edge.yaml" || fail "edge.yaml: the control plane was not rewritten"
grep -q ":$MPS_PORT" "$DATA/config/mps.yaml" || fail "mps.yaml: the listen address was not rewritten"

echo "==> starting openmps, two workers, openvod and the edge node"
"$DATA/bin/openmps" -config "$DATA/config/mps.yaml" >"$DATA/mps.log" 2>&1 &
PIDS="$PIDS $!"
"$DATA/bin/openmps-worker" -config "$DATA/config/mps.yaml" -id worker-a >"$DATA/worker-a.log" 2>&1 &
PIDS="$PIDS $!"
# Two processes on one host need two listen ports; in compose every worker
# is its own container and keeps the same port.
OPENVAAS_WORKER_LISTEN="127.0.0.1:$WORKER_B_PORT" \
    "$DATA/bin/openmps-worker" -config "$DATA/config/mps.yaml" -id worker-b >"$DATA/worker-b.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$MPS_PORT/healthz"; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "MPS did not become healthy"
    sleep 0.2
done
"$DATA/bin/openvod" -config "$DATA/config/vod.yaml" >"$DATA/vod.log" 2>&1 &
PIDS="$PIDS $!"
"$DATA/bin/openvaas-edge" -config "$DATA/config/edge.yaml" >"$DATA/edge.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$VOD_PORT/healthz" &&
    curl -sf -o /dev/null "http://127.0.0.1:$WORKER_PORT/healthz" &&
    curl -sf -o /dev/null "http://127.0.0.1:$WORKER_B_PORT/healthz"; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "VOD or the workers did not become healthy"
    sleep 0.2
done

echo "==> upload -> transcode -> callback -> playback"
ffmpeg -y -hide_banner -loglevel error \
    -f lavfi -i testsrc=size=640x360:rate=25:duration=4 \
    -f lavfi -i sine=frequency=440:duration=4 \
    -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest "$DATA/sample.mp4"
"$DATA/bin/ovaas" upload "$DATA/sample.mp4" --Title "topology" --TemplateGroupId 1 >"$DATA/upload.json" ||
    fail "ovaas upload failed: $(cat "$DATA/upload.json")"
VIDEO_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["VideoId"])' "$DATA/upload.json")" ||
    fail "the upload response has no VideoId: $(cat "$DATA/upload.json")"
echo "    VideoId: $VIDEO_ID"
"$DATA/bin/ovaas" wait "$VIDEO_ID" --max 5m >"$DATA/wait.json" || fail "the transcode task did not finish"
python3 - "$DATA/wait.json" <<'PY' || fail "the transcode task did not succeed"
import json, sys
d = json.load(open(sys.argv[1]))
assert d["Task"]["Status"] == "success", d["Task"]
assert d["Video"]["Status"] == "Normal", d["Video"]
PY
"$DATA/bin/ovaas" play "$VIDEO_ID" >"$DATA/play.json" || fail "ovaas play failed: $(cat "$DATA/play.json")"
MASTER="$(python3 - "$DATA/play.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print(next((p.get("MasterPlayURL") for p in d["PlayInfoList"] if p.get("MasterPlayURL")), d["PlayInfoList"][0]["PlayURL"]))
PY
)"
echo "    master: $MASTER"
# The edge routes by Host header; the play URL uses the tenant's domain.
HOST="$(printf '%s' "$MASTER" | sed -n 's#^[a-z]*://\([^/:]*\).*#\1#p')"
PATHQ="$(printf '%s' "$MASTER" | sed -n 's#^[a-z]*://[^/]*\(/.*\)#\1#p')"
# The edge learns the domain from VOD on its sync interval (10s).
CODE=000
i=0
while [ "$CODE" != 200 ] && [ "$i" -lt 60 ]; do
    CODE="$(curl -s -o "$DATA/master.m3u8" -w '%{http_code}' --resolve "$HOST:$EDGE_PORT:127.0.0.1" "http://$HOST:$EDGE_PORT$PATHQ")"
    i=$((i + 1))
    [ "$CODE" = 200 ] || sleep 0.5
done
[ "$CODE" = 200 ] || fail "the edge returned $CODE for the master playlist"
grep -q '#EXT-X-STREAM-INF' "$DATA/master.m3u8" || fail "the master playlist has no variants"
CODE="$(curl -s -o /dev/null -w '%{http_code}' --resolve "$HOST:$EDGE_PORT:127.0.0.1" "http://$HOST:$EDGE_PORT$PATHQ")"
[ "$CODE" = 200 ] || fail "the edge did not serve the playlist from cache"

echo "==> metrics"
curl -sf "http://127.0.0.1:$MPS_PORT/metrics" | grep -q 'openvaas_mps_workers_online' || fail "no worker metrics on the control plane"
curl -sf "http://127.0.0.1:$WORKER_PORT/metrics" | grep -q 'openvaas_mps_worker_running' || fail "no metrics on worker-a"
curl -sf "http://127.0.0.1:$WORKER_B_PORT/metrics" | grep -q 'openvaas_mps_worker_running' || fail "no metrics on worker-b"

echo "OK: topology verified on real MySQL, Redis and MinIO (upload -> transcode -> callback -> playback through the edge)"
