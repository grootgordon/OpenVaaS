"""Exercise a disposable native or container stack against its loopback APIs."""

import json
import os
from pathlib import Path
import subprocess
import sys
import time

from openvaas import AdminClient, ApiError, IdentityClient, MpsClient, VodClient


def require(condition, description):
    if not condition:
        raise SystemExit(description)


def denied(code, call, **params):
    try:
        call(**params)
    except ApiError as exc:
        require(exc.code == code and exc.request_id, f"Expected {code}, received {exc.code}")
        return
    raise SystemExit(f"Expected {call.__name__} to return {code}")


def client(cls, key, endpoint):
    return cls(key["AccessKeyId"], key["AccessKeySecret"], endpoint=endpoint)


def run():
    cli, sample, vod_port, mps_port = sys.argv[1:]
    vod_url = "http://127.0.0.1:" + str(int(vod_port))
    mps_url = "http://127.0.0.1:" + str(int(mps_port))
    admin = AdminClient(os.environ["OPENVAAS_ROOT_AK"], os.environ["OPENVAAS_ROOT_SK"], endpoint=vod_url)
    users = admin.list_users()["Users"]
    require(all(user["Role"] == "service" for user in users), "Expected a clean stack with demo disabled")
    first = admin.create_user(user_name="business-a")
    second = admin.create_user(user_name="business-b")
    require(not first.get("ProvisioningWarning") and not second.get("ProvisioningWarning"),
            "Account provisioning did not complete")
    key, other = first["AccessKey"], second["AccessKey"]
    owner = client(VodClient, key, vod_url)
    outsider = client(VodClient, other, vod_url)
    keys = client(IdentityClient, key, vod_url)
    readonly = keys.create_access_key(name="reports", scope="readonly")["AccessKey"]
    reader = client(VodClient, readonly, vod_url)
    mps = client(MpsClient, readonly, mps_url)
    require(mps.list_buckets()["RequestId"], "Shared identity failed on MPS")
    denied("Forbidden", reader.create_upload_video, file_name="denied.mp4")
    denied("Forbidden", reader.describe_vod_player_access_key)
    require(outsider.get_vod_overview()["VideoCount"] == 0, "Expected an empty second account")
    print("    OK · two new accounts · shared identity · read-only permissions", flush=True)

    def ovaas(*args):
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("OPENVAAS_", "OPENVOD_", "OPENMPS_"))}
        env.update(OPENVAAS_ENDPOINT=vod_url,
                   OPENVAAS_ACCESS_KEY_ID=key["AccessKeyId"],
                   OPENVAAS_ACCESS_KEY_SECRET=key["AccessKeySecret"])
        result = subprocess.run([cli, *args], env=env, capture_output=True, timeout=330)
        require(result.returncode == 0, f"CLI {args[0]} failed with exit status {result.returncode}")
        return json.loads(result.stdout)

    groups = owner.list_transcode_template_groups()["TranscodeTemplateGroupList"]
    group_id = next(g["TranscodeTemplateGroupId"] for g in groups if g["IsDefault"])
    video_id = ovaas("upload", sample, "--Title", "topology", "--TemplateGroupId", str(group_id))["VideoId"]
    print(f"    VideoId: {video_id}", flush=True)
    denied("InvalidVideo.NotFound", outsider.get_video_info, video_id=video_id)
    denied("InvalidVideo.NotFound", outsider.delete_video, video_id=video_id)
    require(reader.get_video_info(video_id=video_id)["Video"]["VideoId"] == video_id, "Missing own video")
    task = ovaas("wait", video_id, "--max", "5m")
    require(task["Task"]["Status"] == "success" and task["Video"]["Status"] == "Normal", "Transcode failed")
    job = owner.submit_snapshot_job(video_id=video_id, count=1, cover_snapshot=True)
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        jobs = reader.list_snapshot_job(video_id=video_id)["SnapshotJobList"]
        result = next((v for v in jobs if v["JobId"] == job["JobId"]), {})
        if result.get("Status") == "success":
            require(reader.get_video_info(video_id=video_id)["Video"]["CoverURL"], "Missing cover")
            break
        require(result.get("Status") not in ("fail", "canceled"), "Snapshot failed")
        time.sleep(0.5)
    else:
        raise SystemExit("Timed out waiting for the cover")
    require(outsider.get_vod_overview()["VideoCount"] == 0, "Account inventory leaked")
    keys.update_access_key(target_access_key_id=readonly["AccessKeyId"], status="Disabled")
    denied("InvalidAccessKeyId.Disabled", reader.list_videos)
    denied("InvalidAccessKeyId.Disabled", mps.list_buckets)
    print("    OK · account isolation · cover · key revocation on both APIs", flush=True)
    # Rotate the write key only after both services recognize its replacement.
    replacement = keys.create_access_key(name="next", scope="full")["AccessKey"]
    new_owner = client(VodClient, replacement, vod_url)
    new_mps = client(MpsClient, replacement, mps_url)
    new_keys = client(IdentityClient, replacement, vod_url)

    def check_replacement():
        video = new_owner.get_video_info(video_id=video_id)["Video"]
        require(video["VideoId"] == video_id and video["CoverURL"], "Missing video after rotation")
        require(new_mps.list_buckets()["RequestId"], "Missing MPS access after rotation")

    check_replacement()
    new_keys.update_access_key(target_access_key_id=key["AccessKeyId"], status="Disabled")
    denied("InvalidAccessKeyId.Disabled", owner.list_videos)
    denied("InvalidAccessKeyId.Disabled", client(MpsClient, key, mps_url).list_buckets)
    new_keys.delete_access_key(target_access_key_id=key["AccessKeyId"])
    denied("InvalidAccessKeyId.NotFound", owner.list_videos)
    admin.update_user(user_id=first["User"]["UserId"], status="Disabled")
    denied("InvalidAccessKeyId.Disabled", new_owner.list_videos)
    denied("InvalidAccessKeyId.Disabled", new_mps.list_buckets)
    require(outsider.get_vod_overview()["VideoCount"] == 0, "Second account affected by suspension")
    admin.update_user(user_id=first["User"]["UserId"], status="Active")
    check_replacement()
    denied("InvalidAccessKeyId.Disabled", reader.list_videos)
    print("    OK · write key rotation · account suspension and recovery · media preserved", flush=True)
    key = replacement
    play = ovaas("play", video_id)
    subprocess.run([sys.executable, str(Path(__file__).with_name("verify-playback.py"))],
                   input=json.dumps(play).encode(), check=True, timeout=90)


if __name__ == "__main__":
    try:
        run()
    except ApiError as exc:
        raise SystemExit(f"API {exc.code} · HTTP {exc.http_status} · RequestId {exc.request_id}") from None
