"""Upload one local video with the Python SDK and wait for playable output."""

import argparse
import os
from pathlib import Path
import time

from openvaas import ApiError, VodClient, upload_file


def default_group(vod):
    page = 1
    while True:
        result = vod.list_transcode_template_groups(page_no=page, page_size=50)
        groups = result.get("TranscodeTemplateGroupList") or []
        for group in groups:
            if group.get("IsDefault"):
                return group["TranscodeTemplateGroupId"]
        if not groups or page * result["PageSize"] >= result["Total"]:
            raise SystemExit("This account has no default group. Specify --group.")
        page += 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", type=Path)
    parser.add_argument("--group", help="An existing transcode template group ID")
    parser.add_argument("--timeout", type=int, default=900, help="Maximum wait in seconds")
    args = parser.parse_args()
    if not args.file.is_file() or not args.file.stat().st_size:
        parser.error("Choose a non-empty video file")
    if not all(os.getenv(key) for key in ("OPENVAAS_ACCESS_KEY_ID", "OPENVAAS_ACCESS_KEY_SECRET")):
        parser.error("Set OPENVAAS_ACCESS_KEY_ID and OPENVAAS_ACCESS_KEY_SECRET")

    vod = VodClient()
    ticket = vod.create_upload_video(
        file_name=args.file.name,
        file_size=args.file.stat().st_size,
        template_group_id=args.group or default_group(vod),
    )
    video_id = ticket["VideoId"]
    print("VideoId", video_id, flush=True)
    upload_file(ticket, args.file)
    deadline = time.monotonic() + args.timeout
    while time.monotonic() < deadline:
        tasks = vod.list_transcode_task(video_id=video_id, page_size=1).get("TranscodeTaskList") or []
        if tasks:
            task = tasks[0]
            if task["Status"] == "success":
                streams = vod.get_play_info(video_id=video_id)["PlayInfoList"]
                if not streams:
                    raise SystemExit("Transcode completed without playable outputs")
                # Give temporary URLs only to a viewer authorized by your application.
                for stream in streams:
                    print(stream["Definition"], stream["Format"], stream["Width"], "x", stream["Height"])
                return
            if task["Status"] in ("fail", "canceled"):
                raise SystemExit(f"Task {task['TaskId']} ended with {task['Status']} {task.get('ErrorCode', '')}")
        time.sleep(2)
    raise SystemExit("Still processing. Look up this VideoId before submitting another job.")


if __name__ == "__main__":
    try:
        main()
    except ApiError as exc:
        raise SystemExit(f"OpenVaaS {exc.code} · HTTP {exc.http_status} · RequestId {exc.request_id}") from None
