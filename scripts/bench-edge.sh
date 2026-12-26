#!/usr/bin/env bash
# Edge data plane benchmark: runs both engines (openresty, embedded)
# against the same content on this machine and prints one table row per
# scenario. The numbers of docs/ops/EDGE-BENCHMARK.md come from this script.
#
#   ./scripts/bench-edge.sh
#   BENCH_OUT=/tmp/bench ./scripts/bench-edge.sh     # keep the raw JSON
#
# Scenarios per engine, against a local fs store with twenty 1 MiB
# segments (bench/seg-00.ts .. bench/seg-19.ts), one playlist and one
# 2 KiB object:
#   (a) segment 1 MiB, warm cache, 200 connections, 15 s  (bench-plain.test)
#   (b) signed playlist, warm cache, 200 connections, 15 s (bench-auth.test)
#   (c) 2 KiB object, warm cache, 200 connections, 15 s    (bench-plain.test)
#   (d) twenty cold 1 MiB segments, 50 connections, 10 s   (bench-plain.test)
# The cold scenario stops the edge, empties its cache directory and
# starts it again, so both engines fill from the same cold state.
# Both domains carry cache_expired all 3600; bench-auth.test signs with
# URL auth type a and the key below. No control plane is involved.
# Every measured window records the CPU time of the whole server
# process tree (openvaas-edge, the nginx master and its workers) before
# and after; the CPU figures are folded into the raw JSON and printed
# as two extra table columns.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EDGE_BIN="$ROOT/bin/openvaas-edge"
TOOL_BIN="$ROOT/bin/openvaas-edge-bench"
OPENRESTY_BIN="${OPENVAAS_OPENRESTY:-$ROOT/bin/openresty/bin/openresty}"
BENCH_OUT="${BENCH_OUT:-}"
AUTH_KEY="bench-key-0123456789abcdef"
HIT_CONCURRENCY="${BENCH_HIT_CONCURRENCY:-200}"
HIT_DURATION="${BENCH_HIT_DURATION:-15s}"
COLD_CONCURRENCY="${BENCH_COLD_CONCURRENCY:-50}"
COLD_DURATION="${BENCH_COLD_DURATION:-10s}"
SEGMENTS="${BENCH_SEGMENTS:-20}"
# nginx worker processes of the openresty engine: 0 is the shipped default
# (one worker per CPU), so both engines may use every core.
WORKERS="${BENCH_WORKERS:-0}"

WORK="$(mktemp -d /tmp/ov-bench.XXXXXX)"
EDGE_PID=""
trap cleanup EXIT

cleanup() {
  stop_sampler
  stop_edge
  rm -rf "$WORK"
}

die() { echo "bench-edge: $*" >&2; exit 1; }

# ------------------------------------------------------------- preparation

command -v go >/dev/null 2>&1 || die "go is required"
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required"
[ -x "$OPENRESTY_BIN" ] || die "OpenResty not found at $OPENRESTY_BIN; run make openresty or set OPENVAAS_OPENRESTY"

mkdir -p "$WORK/run" "$WORK/raw"
if [ -n "$BENCH_OUT" ]; then
  mkdir -p "$BENCH_OUT"
  RAW="$BENCH_OUT"
else
  RAW="$WORK/raw"
fi

echo "==> Building $EDGE_BIN and $TOOL_BIN"
(cd "$ROOT" && go build -o "$EDGE_BIN" ./cmd/openvaas-edge)
(cd "$ROOT" && go build -o "$TOOL_BIN" ./cmd/openvaas-edge-bench)

echo "==> Preparing the fs store (20 x 1 MiB segments, one playlist, one 2 KiB object)"
OBJ="$WORK/objects/ovod-1001/bench"
mkdir -p "$OBJ"
i=0
while [ "$i" -lt "$SEGMENTS" ]; do
  dd if=/dev/zero of="$OBJ/seg-0$i.ts" bs=1048576 count=1 status=none
  i=$((i + 1))
done
dd if=/dev/zero of="$OBJ/tiny.bin" bs=2048 count=1 status=none
{
  echo "#EXTM3U"
  echo "#EXT-X-VERSION:3"
  echo "#EXT-X-TARGETDURATION:10"
  echo "#EXT-X-MEDIA-SEQUENCE:0"
  i=0
  while [ "$i" -lt "$SEGMENTS" ]; do
    echo "#EXTINF:10.0,"
    echo "bench/seg-0$i.ts"
    i=$((i + 1))
  done
  echo "#EXT-X-ENDLIST"
} > "$OBJ/index.m3u8"

# The persisted domain configuration, the file both engines serve from
# when no control plane is reachable: the openresty manager pushes
# run/domains.json to its data plane, the embedded engine reads
# cache/domains.json.
cat > "$WORK/domains.json" <<EOF
{"Version":1,"Domains":[
 {"DomainName":"bench-plain.test","TenantId":1001,"Status":"Enabled","Bucket":"ovod-1001","Store":"local","OriginType":"oss","OriginAddress":"","UrlAuth":{"Enabled":false,"Type":"","Key":"","Timeout":0},"Referer":{"WhiteList":[],"BlackList":[],"AllowEmpty":true},"CacheExpired":[{"Type":"all","Content":"","TTL":3600}],"IgnoreQueryString":false,"Cors":false,"ResponseHeaders":null},
 {"DomainName":"bench-auth.test","TenantId":1001,"Status":"Enabled","Bucket":"ovod-1001","Store":"local","OriginType":"oss","OriginAddress":"","UrlAuth":{"Enabled":true,"Type":"a","Key":"$AUTH_KEY","Timeout":3600},"Referer":{"WhiteList":[],"BlackList":[],"AllowEmpty":true},"CacheExpired":[{"Type":"all","Content":"","TTL":3600}],"IgnoreQueryString":false,"Cors":false,"ResponseHeaders":null}
]}
EOF

ROWS=""
CONTEXTS=""
CTX_PID=""

# foreign_cpu.py sums the CPU percent of the foreign consumers of one
# sample: the processes of the invoking user outside this benchmark's
# own tree and outside the sampler's own tools.
cat > "$WORK/foreign_cpu.py" <<'PY'
import sys
me = int(sys.argv[1])
# The nginx of the openresty engine runs as "nginx": bin/openresty is a
# launcher script that execs nginx/sbin/nginx. Leaving it out counted the
# server's own workers as foreign load.
skip = ("openvaas-edge", "openvaas-edge-bench", "openresty", "nginx", "ps", "sysctl",
        "awk", "sleep", "python3", "sh", "bash", "tee")
total = 0.0
for line in sys.stdin:
    parts = line.split(None, 2)
    if len(parts) < 3:
        continue
    try:
        cpu = float(parts[0])
        uid = int(parts[1])
    except ValueError:
        continue
    if uid != me:
        continue
    comm = parts[2].rsplit("/", 1)[-1].strip()
    if comm.startswith(skip):
        continue
    total += cpu
print("%.1f" % total)
PY

# start_sampler samples the machine context once per second into a
# file while a scenario runs: the 1 minute load average, the summed
# CPU percent of foreign consumers and whether a tsc, esbuild or
# foreign go process is alive.
# cpu_of prints the summed CPU percent (one sample) of the processes whose
# command line matches the pattern, 0 when there is none.
cpu_of() { # pattern
  local pids
  pids="$(pgrep -f "$1" 2>/dev/null | tr '\n' ',' | sed -e 's/,$//')"
  [ -n "$pids" ] || { echo 0; return; }
  ps -o pcpu= -p "$pids" 2>/dev/null | awk '{s+=$1} END {printf "%.0f", s+0}'
}

start_sampler() { # out_file
  CTX_OUT="$1"
  : > "$CTX_OUT"
  (
    me_uid="$(id -u)"
    while :; do
      load="$(sysctl -n vm.loadavg 2>/dev/null | awk '{print $2}')"
      # A build tool counts as active while it uses CPU: an idle build
      # service that stays resident (esbuild --service) is not load.
      flags=""
      [ "$(cpu_of 'typescript/bin/tsc')" -ge 10 ] && flags="${flags}t"
      [ "$(cpu_of 'esbuild')" -ge 10 ] && flags="${flags}e"
      [ "$(cpu_of '/go')" -ge 10 ] && flags="${flags}g"
      [ -z "$flags" ] && flags="-"
      fcpu="$(ps -axo pcpu=,uid=,comm= 2>/dev/null | python3 "$WORK/foreign_cpu.py" "$me_uid")"
      echo "$load $fcpu $flags" >> "$CTX_OUT"
      sleep 1
    done
  ) &
  CTX_PID=$!
}

stop_sampler() {
  if [ -n "$CTX_PID" ]; then
    kill "$CTX_PID" 2>/dev/null || true
    wait "$CTX_PID" 2>/dev/null || true
    CTX_PID=""
  fi
}

# summarize_context reads the samples of one measured window: the load
# average at the start and at the end, the average foreign CPU share
# and how often the named consumers were alive. A window with more
# than 150 percent foreign CPU cannot produce a usable throughput.
summarize_context() { # outfile
  python3 - "$1" <<'PY'
import sys
lines = []
for line in open(sys.argv[1]):
    parts = line.split()
    if len(parts) == 3:
        lines.append(parts)
if not lines:
    print("no samples")
    sys.exit()
loads = [float(p[0]) for p in lines]
fcpu = [float(p[1]) for p in lines]
flags = [p[2] for p in lines]
avg = sum(fcpu) / len(fcpu)
out = "load %.1f -> %.1f, foreign cpu %.0f%% average" % (loads[0], loads[-1], avg)
n = len(flags)
for ch, name in (("t", "tsc"), ("e", "esbuild"), ("g", "foreign go")):
    share = 100.0 * sum(1 for f in flags if ch in f) / n
    if share > 0:
        out += ", %s active %.0f%% of the time" % (name, share)
if avg > 150.0:
    out += "; foreign load above 150%, throughput of this row is not usable"
print(out)
PY
}

# ------------------------------------------------------------------ helpers

# free_port picks a port the benchmark never collides on.
free_port() {
  while :; do
    p="$(python3 -c '
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()')"
    case "$p" in
      8080|8090|8082|18080|18090|18082) ;;
      *) echo "$p"; return ;;
    esac
  done
}

# sign_key prints the auth_key (type a) of a path, the same formula the
# bench tool applies with -sign.
sign_key() { # path ts
  python3 - "$1" "$2" <<PYEOF
import hashlib, sys
ts = sys.argv[2]
key = "$AUTH_KEY"
sig = hashlib.md5(("-".join([sys.argv[1], ts, "bench", "1001", key])).encode()).hexdigest()
print("-".join([ts, "bench", "1001", sig]))
PYEOF
}

stop_edge() {
  if [ -n "$EDGE_PID" ]; then
    kill -TERM "$EDGE_PID" 2>/dev/null || true
    i=0
    while [ "$i" -lt 300 ]; do
      kill -0 "$EDGE_PID" 2>/dev/null || break
      sleep 0.1
      i=$((i + 1))
    done
    if kill -0 "$EDGE_PID" 2>/dev/null; then
      echo "bench-edge: edge did not exit on SIGTERM, killing" >&2
      kill -KILL "$EDGE_PID" 2>/dev/null || true
    fi
    wait "$EDGE_PID" 2>/dev/null || true
    EDGE_PID=""
  fi
}

# tree_pids prints the server process tree of one pid: the edge manager
# and, for the openresty engine, the nginx master below it and the
# master's workers.
tree_pids() {
  echo "$1"
  local kids k
  kids="$(pgrep -P "$1" 2>/dev/null || true)"
  for k in $kids; do tree_pids "$k"; done
}

# sum_cputime sums a cputime column ("minutes:seconds.hundredths"; a
# leading hours field is ignored, no benchmark window runs that long).
sum_cputime() {
  python3 -c '
import sys
total = 0.0
for line in sys.stdin:
    parts = line.strip().split(":")
    if not parts or parts == [""]:
        continue
    if len(parts) >= 2:
        m, s = parts[-2], parts[-1]
    else:
        m, s = "0", parts[0]
    try:
        total += int(m) * 60 + float(s)
    except ValueError:
        pass
print("%.3f" % total)
'
}

# cpu_tree prints the accumulated CPU seconds of the current server
# process tree.
cpu_tree() {
  if [ -z "$EDGE_PID" ] || ! kill -0 "$EDGE_PID" 2>/dev/null; then
    echo "0"
    return
  fi
  local plist
  plist="$(tree_pids "$EDGE_PID" | tr '\n' ',' | sed -e 's/,$//')"
  ps -o cputime= -p "$plist" 2>/dev/null | sum_cputime
}

start_edge() { # engine port
  local engine="$1" port="$2"
  "$EDGE_BIN" -config "$WORK/edge-$engine.yaml" > "$WORK/edge-$engine.log" 2>&1 &
  EDGE_PID=$!
  wait_healthy "$port"
}

wait_healthy() { # port
  local deadline=$((SECONDS + 45)) body
  while :; do
    body="$(curl -fsS --max-time 2 "http://127.0.0.1:$1/healthz" 2>/dev/null || true)"
    case "$body" in
      *'"status":"ok"'*) case "$body" in *'"domains":2'*) return ;; esac ;;
    esac
    if ! kill -0 "$EDGE_PID" 2>/dev/null; then
      tail -3 "$WORK/edge-"*.log >&2 || true
      die "edge exited during startup"
    fi
    [ "$SECONDS" -ge "$deadline" ] && die "edge never became healthy on $1"
    sleep 0.3
  done
}

write_domains() { # target path
  mkdir -p "$(dirname "$1")"
  cp "$WORK/domains.json" "$1"
}

# parse_result reads one raw JSON run into R_* variables.
parse_result() {
  eval "$(python3 - "$1" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print("R_REQS=%d" % d["requests"])
print("R_RPS=%.1f" % d["requests_per_second"])
print("R_MBPS=%.1f" % (d["bytes_per_second"] / 1000000.0))
print("R_P50=%.1f" % d["latency_ms"]["p50"])
print("R_P90=%.1f" % d["latency_ms"]["p90"])
print("R_P99=%.1f" % d["latency_ms"]["p99"])
cpu = d.get("cpu") or {}
print("R_CPU_REQ=%.2f" % cpu.get("cpu_ms_per_req", 0))
print("R_RPS_CORE=%.0f" % cpu.get("req_s_per_core", 0))
print("R_AVG_CORES=%.2f" % cpu.get("avg_cores_busy", 0))
print("R_ERRORS=%d" % d["errors"])
PY
)"
}

add_row() { # engine scenario
  local row
  row="$(printf '%-9s %-26s %10s %9s %6s %6s %6s %9s %10s %7s\n' "$1" "$2" "$R_RPS" "$R_MBPS" "$R_P50" "$R_P90" "$R_P99" "$R_CPU_REQ" "$R_RPS_CORE" "$R_ERRORS")"
  ROWS="$ROWS$row"$'\n'
  CONTEXTS="$CONTEXTS$(printf 'context %-9s %-26s %s\n' "$1" "$2" "$R_CONTEXT")"$'\n'
}

# add_cpu folds the server CPU of the measured window into the raw
# JSON: the process tree delta, the average number of cores it kept
# busy, the CPU milliseconds per request and the requests per second
# one busy core served.
add_cpu() { # jsonfile cpu_before cpu_after
  python3 - "$1" "$2" "$3" <<'PY'
import json, sys
path, before, after = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
d = json.load(open(path))
delta = after - before
if delta < 0:
    delta = 0.0
wall = d["duration_seconds"]
reqs = d["requests"]
d["cpu"] = {
    "server_cpu_seconds": round(delta, 3),
    "avg_cores_busy": round(delta / wall, 3) if wall > 0 else 0,
    "cpu_ms_per_req": round(delta * 1000.0 / reqs, 3) if reqs else 0,
    "req_s_per_core": round(reqs / delta, 1) if delta > 0.001 else 0,
}
with open(path, "w") as f:
    json.dump(d, f)
PY
}

run_tool() { # name host paths concurrency duration signkey
  local out="$RAW/$1.json" cpu_before cpu_after
  R_CONTEXT=""
  start_sampler "$WORK/$1.ctx"
  cpu_before="$(cpu_tree)"
  if [ -n "$6" ]; then
    "$TOOL_BIN" -url "http://127.0.0.1:$LISTEN_PORT" -host "$2" -path "$3" \
      -concurrency "$4" -duration "$5" -sign "$6" > "$out"
  else
    "$TOOL_BIN" -url "http://127.0.0.1:$LISTEN_PORT" -host "$2" -path "$3" \
      -concurrency "$4" -duration "$5" > "$out"
  fi
  cpu_after="$(cpu_tree)"
  stop_sampler
  add_cpu "$out" "$cpu_before" "$cpu_after"
  R_CONTEXT="$(summarize_context "$WORK/$1.ctx")"
  parse_result "$out"
}

warm_cache() { # port
  local ts ak i
  ts=$(( $(date +%s) + 3000 ))
  i=0
  while [ "$i" -lt "$SEGMENTS" ]; do
    curl -fsS --max-time 30 -H "Host: bench-plain.test" \
      "http://127.0.0.1:$1/bench/seg-0$i.ts" -o /dev/null
    ak="$(sign_key "/bench/seg-0$i.ts" "$ts")"
    curl -fsS --max-time 30 -H "Host: bench-auth.test" \
      "http://127.0.0.1:$1/bench/seg-0$i.ts?auth_key=$ak" -o /dev/null
    i=$((i + 1))
  done
  curl -fsS --max-time 30 -H "Host: bench-plain.test" \
    "http://127.0.0.1:$1/bench/index.m3u8" -o /dev/null
  ak="$(sign_key "/bench/index.m3u8" "$ts")"
  curl -fsS --max-time 30 -H "Host: bench-auth.test" \
    "http://127.0.0.1:$1/bench/index.m3u8?auth_key=$ak" -o /dev/null
  curl -fsS --max-time 30 -H "Host: bench-plain.test" \
    "http://127.0.0.1:$1/bench/tiny.bin" -o /dev/null
}

cold_paths() {
  local i out=""
  i=0
  while [ "$i" -lt "$SEGMENTS" ]; do
    [ -n "$out" ] && out="$out,"
    out="$out/bench/seg-0$i.ts"
    i=$((i + 1))
  done
  echo "$out"
}

# ------------------------------------------------------------------ engines

bench_engine() { # engine
  local engine="$1" port cold
  echo "==> Engine $engine"
  port="$(free_port)"
  LISTEN_PORT="$port"
  sed -e "s|@ENGINE@|$engine|" \
      -e "s|@LISTEN@|127.0.0.1:$port|" \
      -e "s|@OPENRESTY@|$OPENRESTY_BIN|" \
      -e "s|@WORK@|$WORK|" \
      -e "s|@CACHEDIR@|$WORK/cache-$engine|" \
      -e "s|@WORKERS@|$WORKERS|" \
      > "$WORK/edge-$engine.yaml" <<'YEOF'
engine: @ENGINE@
node_id: bench-edge
server:
  listen: "@LISTEN@"
  openresty: "@OPENRESTY@"
  workers: @WORKERS@
cache:
  dir: @CACHEDIR@
storage:
  default: local
  stores:
    local:
      type: fs
      root: @WORK@/objects
control_plane:
  endpoint: http://127.0.0.1:1
  internal_token: bench-unused-token
YEOF

  if [ "$engine" = openresty ]; then
    write_domains "$WORK/run/domains.json"
  else
    write_domains "$WORK/cache-$engine/domains.json"
  fi

  start_edge "$engine" "$port"
  echo "==> Warming the cache"
  warm_cache "$port"

  echo "==> (a) segment 1 MiB, warm, $HIT_CONCURRENCY connections, $HIT_DURATION"
  run_tool "$engine-segment-hit" bench-plain.test "/bench/seg-00.ts" \
    "$HIT_CONCURRENCY" "$HIT_DURATION" ""
  add_row "$engine" "segment 1MiB hit (200c)"

  echo "==> (b) signed playlist, warm, $HIT_CONCURRENCY connections, $HIT_DURATION"
  run_tool "$engine-playlist-signed" bench-auth.test "/bench/index.m3u8" \
    "$HIT_CONCURRENCY" "$HIT_DURATION" "$AUTH_KEY"
  add_row "$engine" "signed playlist (200c)"

  echo "==> (c) small 2 KiB object, warm, $HIT_CONCURRENCY connections, $HIT_DURATION"
  run_tool "$engine-small-hit" bench-plain.test "/bench/tiny.bin" \
    "$HIT_CONCURRENCY" "$HIT_DURATION" ""
  add_row "$engine" "small 2KiB hit (200c)"

  # Cold cache: stop, empty the cache directory, start again. The
  # persisted domains stay where each engine reads them.
  stop_edge
  rm -rf "$WORK/cache-$engine"
  mkdir -p "$WORK/cache-$engine"
  if [ "$engine" != openresty ]; then
    write_domains "$WORK/cache-$engine/domains.json"
  fi
  start_edge "$engine" "$port"

  cold="$(cold_paths)"
  echo "==> (d) twenty cold segments, $COLD_CONCURRENCY connections, $COLD_DURATION"
  run_tool "$engine-cold" bench-plain.test "$cold" "$COLD_CONCURRENCY" "$COLD_DURATION" ""
  add_row "$engine" "cold 20x1MiB (50c)"

  stop_edge
}

bench_engine openresty
bench_engine embedded

echo
echo "Edge data plane benchmark, $(date -u '+%Y-%m-%dT%H:%M:%SZ'), loopback, fs store on this machine"
echo "cpu ms/req and req/s/core are the CPU of the server process tree in the measured window"
printf '%-9s %-26s %10s %9s %6s %6s %6s %9s %10s %7s\n' engine scenario req/s MB/s p50 p90 p99 'cpu ms/req' 'req/s/core' errors
printf '%s\n' "$ROWS"
printf '%s\n' "$CONTEXTS"
echo "raw JSON: $RAW"
