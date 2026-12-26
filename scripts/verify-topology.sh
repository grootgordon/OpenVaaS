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
# minio, ffmpeg, go, python3, and OpenResty for the edge data plane
# (engine: openresty; make openresty or OPENVAAS_OPENRESTY).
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
# Do not inherit service credentials or settings from a developer's shell.
unset OPENVAAS_ACCESS_KEY_ID OPENVAAS_ACCESS_KEY_SECRET OPENVAAS_S3_USE_SSL OPENVAAS_S3_REGION \
    OPENVAAS_REDIS_TLS OPENVAAS_REDIS_MODE OPENVAAS_REDIS_PASSWORD OPENVAAS_WORKER_LABEL_KEY \
    OPENVAAS_WORKER_CAPABILITY
# Relocated builds (conda-forge, tarballs) cannot find their share
# directory on their own: MYSQLD_BASEDIR=/path/to/mysql is passed through.
MYSQLD_ARGS=""
if [ -n "${MYSQLD_BASEDIR:-}" ]; then
    MYSQLD_ARGS="--basedir=$MYSQLD_BASEDIR --lc-messages-dir=$MYSQLD_BASEDIR/share/mysql"
    if [ -d "$MYSQLD_BASEDIR/lib/plugin" ]; then
        MYSQLD_ARGS="$MYSQLD_ARGS --plugin-dir=$MYSQLD_BASEDIR/lib/plugin"
    fi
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
    # Do not dump raw process logs, DSNs or temporary credentials on CI.
    for f in "$DATA"/*.log; do
        if [ -s "$f" ]; then
            echo "    $(basename "$f"): $(wc -l < "$f") lines" >&2
        fi
    done
    exit 1
}

# The edge data plane needs OpenResty on the host (engine: openresty).
# Find it like the manager does and export it, so the edge process does
# not depend on the working directory.
if [ -z "${OPENVAAS_OPENRESTY:-}" ] || [ ! -x "${OPENVAAS_OPENRESTY:-}" ]; then
    OPENVAAS_OPENRESTY="$(command -v openresty 2>/dev/null || true)"
    if [ -z "$OPENVAAS_OPENRESTY" ]; then
        for c in /usr/local/openresty/bin/openresty /opt/openresty/bin/openresty \
            "$ROOT/bin/openresty/bin/openresty"; do
            if [ -x "$c" ]; then
                OPENVAAS_OPENRESTY="$c"
                break
            fi
        done
    fi
fi
if [ -z "$OPENVAAS_OPENRESTY" ] || [ ! -x "$OPENVAAS_OPENRESTY" ]; then
    fail "OpenResty is required on the host for the edge (engine: openresty): run make openresty or set OPENVAAS_OPENRESTY"
fi
export OPENVAAS_OPENRESTY

# Probe every local port before provisioning the scratch accounts.
python3 - "$MPS_PORT" "$VOD_PORT" "$EDGE_PORT" "$WORKER_PORT" "$WORKER_B_PORT" "$MYSQL_PORT" "$REDIS_PORT" "$MINIO_PORT" <<'PY'
import socket, sys
for port in sys.argv[1:]:
    with socket.socket() as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            sock.bind(("127.0.0.1", int(port)))
        except OSError:
            raise SystemExit(f"Port {port} is already in use")
PY
echo "==> building"
(cd "$ROOT" && go build -o "$DATA/bin/" ./cmd/openmps ./cmd/openmps-worker ./cmd/openvod ./cmd/openvaas-edge ./cmd/ovaas)

test_secret() {
    python3 -c 'import secrets;print(secrets.token_hex(32))'
}
echo "==> starting MySQL, Redis and MinIO"
db_password="$(test_secret)"
OPENVAAS_S3_ACCESS_KEY="$(python3 -c 'import secrets;print(secrets.token_hex(10))')"
OPENVAAS_S3_SECRET_KEY="$(python3 -c 'import secrets;print(secrets.token_hex(20))')"
mkdir -p "$DATA/mysql/data"
"${MYSQLD_BIN:-mysqld}" --no-defaults $MYSQLD_ARGS --initialize-insecure --datadir="$DATA/mysql/data" >/dev/null 2>&1 || fail "mysqld --initialize-insecure"
# Disable the shared X protocol port (33060) where the plugin is built
# in. The loose prefix lets MySQL 5.7 builds without this plugin start.
"${MYSQLD_BIN:-mysqld}" --no-defaults $MYSQLD_ARGS --datadir="$DATA/mysql/data" --bind-address=127.0.0.1 \
    --port="$MYSQL_PORT" --socket="$DATA/mysql.sock" --loose-mysqlx=0 --log-error="$DATA/mysqld.log" &
PIDS="$PIDS $!"
i=0
until mysql --no-defaults --socket="$DATA/mysql.sock" -u root -e "SELECT 1" >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "MySQL did not become ready"
    sleep 0.3
done
# Use the scratch server's socket for initialization, then run the
# applications with grants scoped to one database, as in the container test.
mysql --no-defaults --socket="$DATA/mysql.sock" -u root <<SQL
CREATE DATABASE openvaas CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
CREATE USER 'openvaas'@'127.0.0.1' IDENTIFIED BY '$db_password';
GRANT ALL ON openvaas.* TO 'openvaas'@'127.0.0.1';
ALTER USER 'root'@'localhost' IDENTIFIED BY '$(test_secret)';
SQL
redis-server --port "$REDIS_PORT" --bind 127.0.0.1 --save '' --appendonly no --dir "$DATA" >"$DATA/redis.log" 2>&1 &
PIDS="$PIDS $!"
# Older native MinIO binaries use ACCESS_KEY / SECRET_KEY.
MINIO_ACCESS_KEY="$OPENVAAS_S3_ACCESS_KEY" MINIO_SECRET_KEY="$OPENVAAS_S3_SECRET_KEY" \
MINIO_ROOT_USER="$OPENVAAS_S3_ACCESS_KEY" MINIO_ROOT_PASSWORD="$OPENVAAS_S3_SECRET_KEY" \
    "${MINIO_BIN:-minio}" server "$DATA/minio" --address "127.0.0.1:$MINIO_PORT" >"$DATA/minio.log" 2>&1 &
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
OPENVAAS_ROOT_AK=openvaas-acceptance
OPENMPS_SERVICE_AK=openmps-service
OPENVAAS_DEMO_AK=""
OPENVOD_CNAME_SUFFIX=openvod.local
OPENVAAS_S3_ENDPOINT="127.0.0.1:$MINIO_PORT"
OPENVAAS_DB_DRIVER=mysql
OPENVAAS_MYSQL_DSN="openvaas:$db_password@tcp(127.0.0.1:$MYSQL_PORT)/openvaas"
OPENVAAS_DISPATCH_MODE=queue
OPENVAAS_REDIS_ADDR="127.0.0.1:$REDIS_PORT"
export OPENVOD_REDIS_ADDR="$OPENVAAS_REDIS_ADDR"
OPENVAAS_MASTER_KEY="$(python3 -c 'import secrets,base64;print(base64.b64encode(secrets.token_bytes(32)).decode())')"
OPENVAAS_ROOT_SK="$(test_secret)"
OPENMPS_SERVICE_SK="$(test_secret)"
export OPENVAAS_DEMO_ENABLED=false
OPENVAAS_DEMO_SK=""
OPENVAAS_INTERNAL_TOKEN="$(test_secret)"
OPENMPS_CALLBACK_SECRET="$(test_secret)"
OPENVAAS_WORKER_LISTEN="127.0.0.1:$WORKER_PORT"
OPENVOD_PUBLIC_ENDPOINT="http://127.0.0.1:$VOD_PORT"
OPENVOD_PLAYBACK_PORT="$EDGE_PORT"
export OPENVAAS_S3_ENDPOINT OPENVAAS_S3_ACCESS_KEY OPENVAAS_S3_SECRET_KEY OPENVAAS_DB_DRIVER OPENVAAS_MYSQL_DSN \
    OPENVAAS_DISPATCH_MODE OPENVAAS_REDIS_ADDR OPENVAAS_MASTER_KEY \
    OPENVAAS_ROOT_AK OPENVAAS_ROOT_SK OPENMPS_SERVICE_AK OPENMPS_SERVICE_SK OPENVAAS_DEMO_AK OPENVAAS_DEMO_SK \
    OPENVAAS_INTERNAL_TOKEN OPENMPS_CALLBACK_SECRET OPENVAAS_WORKER_LISTEN \
    OPENVOD_PUBLIC_ENDPOINT OPENVOD_PLAYBACK_PORT OPENVOD_CNAME_SUFFIX

# The container configurations, with the container hostnames and the
# container ports rewritten for local processes.
mkdir -p "$DATA/config" "$DATA/work" "$DATA/cache"
sed -e "s#listen: \":8090\"#listen: \"127.0.0.1:$MPS_PORT\"#" -e "s#/var/lib/openvaas/work#$DATA/work#" \
    "$ROOT/deploy/config/mps.yaml" >"$DATA/config/mps.yaml"
sed -e "s#listen: \":8080\"#listen: \"127.0.0.1:$VOD_PORT\"#" \
    -e "s#http://mps:8090#http://127.0.0.1:$MPS_PORT#g" \
    -e "s#http://vod:8080#http://127.0.0.1:$VOD_PORT#g" \
    "$ROOT/deploy/config/vod.yaml" >"$DATA/config/vod.yaml"
sed -e "s#listen: \":8080\"#listen: \"127.0.0.1:$EDGE_PORT\"#" \
    -e "s#http://vod:8080#http://127.0.0.1:$VOD_PORT#g" \
    -e "s#/var/lib/openvaas/cache#$DATA/cache#" \
    "$ROOT/deploy/config/edge.yaml" >"$DATA/config/edge.yaml"
grep -q "127.0.0.1:$MPS_PORT" "$DATA/config/vod.yaml" || fail "vod.yaml: the MPS endpoint was not rewritten"
grep -q "127.0.0.1:$VOD_PORT" "$DATA/config/vod.yaml" || fail "vod.yaml: the callback URL was not rewritten"
grep -q "127.0.0.1:$VOD_PORT" "$DATA/config/edge.yaml" || fail "edge.yaml: the control plane was not rewritten"
grep -q ":$MPS_PORT" "$DATA/config/mps.yaml" || fail "mps.yaml: the listen address was not rewritten"

echo "==> starting openmps, two workers, openvod and the edge node"
# Match the credentials and startup order of the Compose services. Use
# exec so the cleanup trap tracks the actual process for each service.
(
    unset OPENVAAS_INTERNAL_TOKEN OPENMPS_CALLBACK_SECRET
    exec "$DATA/bin/openmps" -config "$DATA/config/mps.yaml"
) >"$DATA/mps.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$MPS_PORT/healthz"; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "MPS did not become healthy"
    sleep 0.2
done
for worker in a b; do
    (
        unset OPENVAAS_ROOT_AK OPENVAAS_ROOT_SK OPENMPS_SERVICE_SK OPENMPS_CALLBACK_SECRET \
            OPENVAAS_INTERNAL_TOKEN OPENVAAS_DEMO_ENABLED OPENVAAS_DEMO_AK OPENVAAS_DEMO_SK
        if [ "$worker" = b ]; then
            export OPENVAAS_WORKER_LISTEN="127.0.0.1:$WORKER_B_PORT"
        fi
        exec "$DATA/bin/openmps-worker" -config "$DATA/config/mps.yaml" -id "worker-$worker"
    ) >"$DATA/worker-$worker.log" 2>&1 &
    PIDS="$PIDS $!"
done
"$DATA/bin/openvod" -config "$DATA/config/vod.yaml" >"$DATA/vod.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$VOD_PORT/healthz" &&
    curl -sf -o /dev/null "http://127.0.0.1:$WORKER_PORT/healthz" &&
    curl -sf -o /dev/null "http://127.0.0.1:$WORKER_B_PORT/healthz"; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "VOD or the workers did not become healthy"
    sleep 0.2
done

(
    unset OPENVAAS_MASTER_KEY OPENVAAS_ROOT_AK OPENVAAS_ROOT_SK OPENMPS_SERVICE_SK OPENMPS_CALLBACK_SECRET \
        OPENVAAS_DEMO_AK OPENVAAS_DEMO_SK OPENVAAS_MYSQL_DSN
    exec "$DATA/bin/openvaas-edge" -config "$DATA/config/edge.yaml"
) >"$DATA/edge.log" 2>&1 &
PIDS="$PIDS $!"
i=0
until curl -sf -o /dev/null "http://127.0.0.1:$EDGE_PORT/healthz"; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && fail "Edge did not become healthy"
    sleep 0.2
done

echo "==> upload -> transcode -> callback -> playback"
ffmpeg -y -hide_banner -loglevel error \
    -f lavfi -i testsrc=size=640x360:rate=25:duration=4 \
    -f lavfi -i sine=frequency=440:duration=4 \
    -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest "$DATA/sample.mp4"
PYTHONPATH="$ROOT/sdk/python" python3 "$ROOT/scripts/verify-accounts.py" \
    "$DATA/bin/ovaas" "$DATA/sample.mp4" "$VOD_PORT" "$MPS_PORT" || fail "account and delivery checks failed"

echo "==> metrics"
curl -sf "http://127.0.0.1:$MPS_PORT/metrics" | grep -q 'openvaas_mps_workers_online' || fail "no worker metrics on the control plane"
curl -sf "http://127.0.0.1:$WORKER_PORT/metrics" | grep -q 'openvaas_mps_worker_running' || fail "no metrics on worker-a"
curl -sf "http://127.0.0.1:$WORKER_B_PORT/metrics" | grep -q 'openvaas_mps_worker_running' || fail "no metrics on worker-b"

echo "OK: topology verified on real MySQL, Redis and MinIO (upload -> transcode -> callback -> playback through the edge)"
