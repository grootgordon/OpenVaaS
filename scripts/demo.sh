#!/usr/bin/env bash
# End-to-end demo: upload a generated sample, transcode it, print play URLs
# and pull the HLS master playlist through the CDN edge.
#
#   ./bin/openvaas serve --data ./data &     # in another terminal
#   ./scripts/demo.sh
#
# Environment:
#   OPENVAAS_ENDPOINT           VOD endpoint (default http://127.0.0.1:8080)
#   OPENVAAS_ACCESS_KEY_ID      default openvaas-demo
#   OPENVAAS_ACCESS_KEY_SECRET  default openvaas-demo-secret
#   OPENVAAS_TEMPLATE_GROUP_ID  default 1 (the built-in standard group)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLI="${OVAAS:-$ROOT/bin/ovaas}"
export OPENVAAS_ENDPOINT="${OPENVAAS_ENDPOINT:-http://127.0.0.1:8080}"
export OPENVAAS_ACCESS_KEY_ID="${OPENVAAS_ACCESS_KEY_ID:-openvaas-demo}"
export OPENVAAS_ACCESS_KEY_SECRET="${OPENVAAS_ACCESS_KEY_SECRET:-openvaas-demo-secret}"
GROUP_ID="${OPENVAAS_TEMPLATE_GROUP_ID:-1}"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-demo.XXXXXX")"

for tool in "$CLI" ffmpeg python3 curl; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing dependency: $tool" >&2; exit 1; }
done

echo "==> Generating a 6 second sample"
SAMPLE="$WORK/sample.mp4"
ffmpeg -y -hide_banner -loglevel error \
  -f lavfi -i testsrc=size=640x360:rate=25:duration=6 \
  -f lavfi -i sine=frequency=440:duration=6 \
  -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest "$SAMPLE"

echo "==> Uploading with automatic transcoding (template group $GROUP_ID)"
"$CLI" upload "$SAMPLE" --Title "OpenVaaS demo" --TemplateGroupId "$GROUP_ID" > "$WORK/upload.json"
VIDEO_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["VideoId"])' "$WORK/upload.json")"
echo "    VideoId: $VIDEO_ID"

echo "==> Waiting for the transcode task"
"$CLI" wait "$VIDEO_ID" --max 15m > "$WORK/wait.json"
python3 - "$WORK/wait.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print("    task:", d["Task"]["Status"], "| video:", d["Video"]["Status"], "| duration:", d["Video"]["Duration"], "s")
PY

echo "==> Play information"
"$CLI" play "$VIDEO_ID" > "$WORK/play.json"
python3 - "$WORK/play.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
for p in d["PlayInfoList"]:
    print("   ", p["Definition"], p["Format"], f'{p["Width"]}x{p["Height"]}', p["Bitrate"], "Mbps")
    print("    ", p["PlayURL"])
PY
MASTER_URL="$(python3 - "$WORK/play.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
master = next((p.get("MasterPlayURL") for p in d["PlayInfoList"] if p.get("MasterPlayURL")), None)
print(master or d["PlayInfoList"][0]["PlayURL"])
PY
)"

echo "==> Fetching the HLS master playlist through the edge"
read -r HOST PORT PATH_QUERY <<<"$(python3 - "$MASTER_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
print(u.hostname, u.port or 80, u.path + ("?" + u.query if u.query else ""))
PY
)"
curl -fsS -D "$WORK/headers.txt" --resolve "$HOST:$PORT:127.0.0.1" "http://$HOST:$PORT$PATH_QUERY" -o "$WORK/master.m3u8"
grep -iE '^(HTTP/|x-cache:|content-type:)' "$WORK/headers.txt" | sed 's/^/    /'
sed 's/^/    /' "$WORK/master.m3u8"

echo "==> Second request (cache hit expected)"
curl -fsS -D - --resolve "$HOST:$PORT:127.0.0.1" "http://$HOST:$PORT$PATH_QUERY" -o /dev/null | grep -i '^x-cache:' | sed 's/^/    /'

echo "==> Request without a signature (403 expected)"
curl -s -o /dev/null -w '    HTTP %{http_code}\n' --resolve "$HOST:$PORT:127.0.0.1" "http://$HOST:$PORT${PATH_QUERY%%\?*}"

PLAYER_URL="$("$CLI" play "$VIDEO_ID" --auth | python3 -c 'import json,sys; print(json.load(sys.stdin)["PlayerURL"])')"
echo
echo "Player:  $PLAYER_URL"
echo "Console: $OPENVAAS_ENDPOINT/console/"
echo "Work directory: $WORK"
