#!/usr/bin/env bash
# End-to-end demo: generate a video, transcode it and verify signed HLS
# through the local edge. Temporary playback credentials stay off stdout.
#
#   ./bin/openvaas serve --data ./data &     # in another terminal
#   ./scripts/demo.sh
#
# Environment:
#   OPENVAAS_ENDPOINT           VOD endpoint (default http://127.0.0.1:8080)
#   OPENVAAS_ACCESS_KEY_ID      default openvaas-demo
#   OPENVAAS_ACCESS_KEY_SECRET  default openvaas-demo-secret
#   OPENVAAS_TEMPLATE_GROUP_ID  defaults to the account’s default group
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLI="${OVAAS:-$ROOT/bin/ovaas}"
export OPENVAAS_ENDPOINT="${OPENVAAS_ENDPOINT:-http://127.0.0.1:8080}"
export OPENVAAS_ACCESS_KEY_ID="${OPENVAAS_ACCESS_KEY_ID:-openvaas-demo}"
export OPENVAAS_ACCESS_KEY_SECRET="${OPENVAAS_ACCESS_KEY_SECRET:-openvaas-demo-secret}"
GROUP_ID="${OPENVAAS_TEMPLATE_GROUP_ID:-}"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-demo.XXXXXX")"

trap 'rm -rf "$WORK"' EXIT
for tool in "$CLI" ffmpeg python3; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing dependency: $tool" >&2; exit 1; }
done

if [[ -z "$GROUP_ID" ]]; then
  GROUP_ID="$("$CLI" ListTranscodeTemplateGroups | python3 -c '
import json,sys
groups = json.load(sys.stdin)["TranscodeTemplateGroupList"]
print(next((g["TranscodeTemplateGroupId"] for g in groups if g["IsDefault"]), ""))
')"
  [[ -n "$GROUP_ID" ]] || { echo "No default template group" >&2; exit 1; }
fi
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

echo "==> Checking playback through the local edge"
"$CLI" play "$VIDEO_ID" | python3 "$ROOT/scripts/verify-playback.py"
echo "Open $OPENVAAS_ENDPOINT/console/ to watch OpenVaaS demo."
