#!/bin/sh
# Replay the whole test suite against a real MySQL server (M1 /
# DESIGN-PLATFORM.md 8.4: both migration dialects must pass integration
# tests).
#
#   scripts/test-mysql.sh            # starts a scratch mysqld, runs `go test -p 1 ./...`
#   scripts/test-mysql.sh ./pkg/...  # custom package list
#   OPENVAAS_TEST_MYSQL_DSN='root:pw@tcp(127.0.0.1:3306)/' scripts/test-mysql.sh
#                                    # use an existing server instead; the user
#                                    # needs CREATE/DROP DATABASE
#
# Requirements for the scratch server: mysqld in PATH (or MYSQLD_BIN), the
# mysql client for the readiness probe. The server listens on 127.0.0.1 only,
# uses a scratch data directory and is wiped afterwards. Every test creates
# and drops its own schema.
set -eu

if [ -n "${OPENVAAS_TEST_MYSQL_DSN:-}" ]; then
    echo "using the server from OPENVAAS_TEST_MYSQL_DSN"
    go test -p 1 -count=1 "$@"
    exit $?
fi

MYSQLD_BIN="${MYSQLD_BIN:-mysqld}"
# Relocated builds (conda-forge, tarballs) cannot find their share
# directory on their own: MYSQLD_BASEDIR=/path/to/mysql is passed through.
MYSQLD_ARGS=""
if [ -n "${MYSQLD_BASEDIR:-}" ]; then
    MYSQLD_ARGS="--basedir=$MYSQLD_BASEDIR --lc-messages-dir=$MYSQLD_BASEDIR/share/mysql"
    if [ -d "$MYSQLD_BASEDIR/lib/plugin" ]; then
        MYSQLD_ARGS="$MYSQLD_ARGS --plugin-dir=$MYSQLD_BASEDIR/lib/plugin"
    fi
fi
PORT="${OPENVAAS_TEST_MYSQL_PORT:-33890}"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-mysql.XXXXXX")"
SOCK="$DATA/mysql.sock"
LOG="$DATA/mysqld.log"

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
    if [ -n "${MYSQLD_PID:-}" ]; then
        stop "$MYSQLD_PID"
    fi
    rm -rf "$DATA"
}
trap cleanup EXIT INT TERM

if ! command -v "$MYSQLD_BIN" >/dev/null 2>&1; then
    echo "mysqld not found (set MYSQLD_BIN or OPENVAAS_TEST_MYSQL_DSN)" >&2
    exit 1
fi
# A server left on the port would answer the readiness probe below and
# the tests would silently run against it instead of the scratch server.
if mysql --no-defaults -h 127.0.0.1 -P "$PORT" -u root -e "SELECT 1" >/dev/null 2>&1; then
    echo "a MySQL server already listens on 127.0.0.1:$PORT" >&2
    echo "(set OPENVAAS_TEST_MYSQL_PORT to another port, or OPENVAAS_TEST_MYSQL_DSN to use that server)" >&2
    exit 1
fi

echo "initializing mysqld data directory $DATA/data"
mkdir -p "$DATA/data"
"$MYSQLD_BIN" --no-defaults $MYSQLD_ARGS --initialize-insecure --datadir="$DATA/data" >/dev/null 2>&1 || {
    echo "mysqld --initialize-insecure failed" >&2
    exit 1
}

echo "starting mysqld on 127.0.0.1:$PORT"
# Disable the shared X protocol port (33060) where the plugin is built
# in. The loose prefix lets MySQL 5.7 builds without this plugin start.
"$MYSQLD_BIN" --no-defaults $MYSQLD_ARGS \
    --datadir="$DATA/data" \
    --bind-address=127.0.0.1 --port="$PORT" --socket="$SOCK" --loose-mysqlx=0 \
    --log-error="$LOG" &
MYSQLD_PID=$!

ready=0
i=0
while [ "$i" -lt 150 ]; do
    if mysql --no-defaults -h 127.0.0.1 -P "$PORT" -u root -e "SELECT 1" >/dev/null 2>&1; then
        ready=1
        break
    fi
    if ! kill -0 "$MYSQLD_PID" 2>/dev/null; then
        echo "mysqld exited early:" >&2
        tail -20 "$LOG" >&2 || true
        exit 1
    fi
    i=$((i + 1))
    sleep 0.3
done
if [ "$ready" != 1 ]; then
    echo "mysqld did not become ready:" >&2
    tail -20 "$LOG" >&2 || true
    exit 1
fi
mysql --no-defaults -h 127.0.0.1 -P "$PORT" -u root -e "SELECT VERSION()"
echo "mysqld is ready"

# Packages run sequentially (-p 1): every test creates and drops its own
# schema, and sequential packages keep failure messages readable.
OPENVAAS_TEST_MYSQL_DSN="root@tcp(127.0.0.1:$PORT)/" \
    go test -p 1 -count=1 "$@"
