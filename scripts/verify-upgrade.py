"""Rehearse an all-in-one SQLite or MySQL upgrade and backup restore on loopback."""

import argparse
import base64
from contextlib import contextmanager, ExitStack
import http.client
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time

from openvaas import AdminClient, ApiError, IdentityClient, VodClient, upload_file


def require(value, message):
    if not value:
        raise SystemExit(message)


def local_ports():
    with ExitStack() as stack:
        sockets = [stack.enter_context(socket.socket()) for _ in range(3)]
        for sock in sockets:
            sock.bind(("127.0.0.1", 0))
        return [sock.getsockname()[1] for sock in sockets]


def ready(port):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
    try:
        conn.request("GET", "/healthz")
        return conn.getresponse().status == 200
    except (OSError, http.client.HTTPException):
        return False
    finally:
        conn.close()


def find_openresty():
    """OpenResty executable for the edge data plane, or None.

    The candidate all-in-one binary runs the edge with engine: openresty,
    so the rehearsal host needs it. Searched like the manager: the
    OPENVAAS_OPENRESTY environment variable, PATH, the standard install
    locations and the repository build.
    """
    candidates = [os.environ.get("OPENVAAS_OPENRESTY"), shutil.which("openresty"),
                  "/usr/local/openresty/bin/openresty", "/opt/openresty/bin/openresty",
                  str(ROOT / "bin" / "openresty" / "bin" / "openresty")]
    for cand in candidates:
        if cand and os.path.isfile(cand) and os.access(cand, os.X_OK):
            return cand
    return None


@contextmanager
def scratch_mysql(data):
    """One native process at a time, private Unix socket, no network listener."""
    root = data / "mysql"
    sock = data.parent / "mysql.sock"
    fresh = not root.exists()
    base = os.environ.get("MYSQLD_BASEDIR")
    mysqld = [os.environ.get("MYSQLD_BIN", "mysqld"), "--no-defaults", f"--datadir={root}"]
    if base:
        mysqld.extend([f"--basedir={base}", f"--lc-messages-dir={base}/share/mysql"])
        if (Path(base) / "lib/plugin").is_dir():
            mysqld.append(f"--plugin-dir={base}/lib/plugin")
    quiet = dict(stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    if fresh:
        root.mkdir(parents=True)
        init = subprocess.run([*mysqld, "--initialize-insecure"], timeout=120, **quiet)
        require(init.returncode == 0, "Failed to initialize the scratch MySQL data directory")
    client = ["mysql", "--no-defaults", "--protocol=SOCKET", f"--socket={sock}",
              "--user=root", "--skip-password"]
    proc = subprocess.Popen([*mysqld, "--skip-networking", "--loose-mysqlx=0",
                             f"--socket={sock}", f"--pid-file={data.parent}/mysqld.pid"], **quiet)
    try:
        deadline = time.monotonic() + 60
        while True:
            require(proc.poll() is None and time.monotonic() < deadline, "Scratch MySQL did not start")
            if sock.exists() and subprocess.run([*client, "-e", "SELECT 1"], timeout=5, **quiet).returncode == 0:
                break
            time.sleep(0.25)
        if fresh:
            password = secrets.token_hex(24)
            sql = ("CREATE DATABASE openvaas CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;\n"
                   f"CREATE USER 'openvaas'@'localhost' IDENTIFIED BY '{password}';\n"
                   "GRANT ALL ON openvaas.* TO 'openvaas'@'localhost';\n")
            result = subprocess.run(client, input=sql.encode(), timeout=20, **quiet)
            require(result.returncode == 0, "Failed to provision the isolated MySQL schema")
            database = {"driver": "mysql", "dsn": f"openvaas:{password}@unix({sock})/openvaas"}
            config = {"database": database, "identity": {"database": database},
                      "security": {"master_key": base64.b64encode(secrets.token_bytes(32)).decode()}}
            (data / "config").mkdir(mode=0o700)
            for name in ("mps.yaml", "vod.yaml"):
                path = data / "config" / name
                path.touch(mode=0o600)
                path.write_text(json.dumps(config))
        yield
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=60)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise SystemExit("Scratch MySQL did not stop cleanly") from None
        require(proc.returncode == 0, f"Scratch MySQL exited with {proc.returncode}")


@contextmanager
def serve(binary, data, ports, mysql):
    with ExitStack() as stack:
        if mysql:
            stack.enter_context(scratch_mysql(data))
        stack.enter_context(serve_app(binary, data, ports))
        if mysql:
            require(not any(p.exists() for p in (data / "identity.db", data / "vod/vod.db",
                                                  data / "mps/mps.db")), "Unexpected SQLite fallback")
        yield


@contextmanager
def serve_app(binary, data, ports):
    args = [str(binary.resolve()), "serve", "--data", str(data)]
    for service, port in zip(("vod", "mps", "edge"), ports):
        args.extend([f"--{service}-listen", f"127.0.0.1:{port}"])
    env = {k: v for k, v in os.environ.items() if not k.startswith(("OPENVAAS_", "OPENVOD_", "OPENMPS_"))}
    resty = find_openresty()
    if resty:
        env["OPENVAAS_OPENRESTY"] = resty
    proc = subprocess.Popen(args, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        deadline = time.monotonic() + 45
        while not all(ready(port) for port in ports):
            require(proc.poll() is None and time.monotonic() < deadline, f"{binary.name} failed to start")
            time.sleep(0.2)
        yield
    finally:
        if proc.poll() is None:
            proc.send_signal(signal.SIGINT)
            try:
                proc.wait(timeout=30)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise SystemExit(f"{binary.name} did not stop cleanly") from None
        require(proc.returncode == 0, f"{binary.name} exited with {proc.returncode}")


def part(port, ticket, path, data=None):
    auth = json.loads(base64.b64decode(ticket["UploadAuth"]))
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=30)
    try:
        conn.request("PUT" if data else "POST", "/upload/video/" + ticket["VideoId"] + path,
                     body=data, headers={"X-Upload-Token": auth["UploadToken"]})
        response = conn.getresponse()
        require(response.status == 200, f"Part request returned HTTP {response.status}")
        response.read()
    finally:
        conn.close()


def playback(client, video_id):
    play = client.get_play_info(video_id=video_id)
    subprocess.run([sys.executable, str(Path(__file__).with_name("verify-playback.py"))],
                   input=json.dumps(play).encode(), check=True, timeout=90)


def rehearse(args, work):
    if find_openresty() is None:
        raise SystemExit("OpenResty is required on the host for the candidate binary "
                         "(the edge data plane): run make openresty or set OPENVAAS_OPENRESTY")
    ports = local_ports()
    url = f"http://127.0.0.1:{ports[0]}"
    original, migrated = work / "original", work / "migrated"
    media = work / "before.mp4"
    subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
                    "testsrc=size=320x180:rate=25:duration=3", "-f", "lavfi", "-i",
                    "sine=duration=3", "-pix_fmt", "yuv420p", "-c:v", "libx264",
                    "-c:a", "aac", "-shortest", str(media)], check=True)
    data = media.read_bytes()
    half = len(data) // 2
    print("==> baseline: provision a business, complete one video and leave another pending", flush=True)
    with serve(args.baseline, original, ports, args.mysql):
        admin = AdminClient("openvaas-root", "openvaas-root-secret", endpoint=url)
        account = admin.create_user(user_name="upgrade-check")
        key = account["AccessKey"]
        owner = VodClient(key["AccessKeyId"], key["AccessKeySecret"], endpoint=url)
        identity = IdentityClient(key["AccessKeyId"], key["AccessKeySecret"], endpoint=url)
        reader = identity.create_access_key(name="surviving-key", scope="readonly")["AccessKey"]
        client = VodClient(reader["AccessKeyId"], reader["AccessKeySecret"], endpoint=url)
        groups = owner.list_transcode_template_groups()["TranscodeTemplateGroupList"]
        group = next(g["TranscodeTemplateGroupId"] for g in groups if g["IsDefault"])
        ticket = owner.create_upload_video(file_name=media.name, file_size=len(data), template_group_id=group)
        video_id = ticket["VideoId"]
        upload_file(ticket, media)
        deadline = time.monotonic() + 180
        while time.monotonic() < deadline:
            tasks = owner.list_transcode_task(video_id=video_id)["TranscodeTaskList"]
            if tasks and tasks[0]["Status"] == "success":
                break
            time.sleep(1)
        else:
            raise SystemExit("Baseline transcode timed out")
        pending = owner.create_upload_video(file_name="pending.mp4", file_size=len(data))
        part(ports[0], pending, "?part=1&parts=2", data[:half])
    # Only migrate a cold copy. Never start the older code on the new schema.
    shutil.copytree(original, migrated)
    print("==> candidate: read old media, finish the pending upload, issue a new account", flush=True)
    with serve(args.candidate, migrated, ports, args.mysql):
        playback(client, video_id)
        renewed = owner.refresh_upload_video(video_id=pending["VideoId"])
        part(ports[0], renewed, "?part=2&parts=2", data[half:])
        part(ports[0], renewed, "/complete?parts=2")
        info = client.get_video_info(video_id=pending["VideoId"])["Video"]
        require(info["SourceInfo"]["SourceSize"] == len(data), "Unexpected merged source length")
        newer = admin.create_user(user_name="after-upgrade")
        require(int(newer["User"]["UserId"]) > int(account["User"]["UserId"]), "Account ID reused")
        identity.update_access_key(target_access_key_id=reader["AccessKeyId"], status="Disabled")
    print("==> candidate restart: check durable media and revocation", flush=True)
    with serve(args.candidate, migrated, ports, args.mysql):
        require(owner.get_vod_overview()["VideoCount"] == 2, "Lost video after restart")
        try:
            client.get_video_info(video_id=video_id)
        except ApiError as err:
            require(err.code == "InvalidAccessKeyId.Disabled", "Unexpected key status")
        else:
            raise SystemExit("Revoked key authenticated again")
    print("==> restore: check the untouched backup with the baseline binary", flush=True)
    with serve(args.baseline, original, ports, args.mysql):
        playback(client, video_id)
        video = owner.get_video_info(video_id=pending["VideoId"])["Video"]
        require(video["Status"] == "Uploading", "The baseline backup was modified")
    print("OK: upgrade, restart and backup restore")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mysql", action="store_true",
                        help="Start an isolated native mysqld with a private socket for each phase")
    parser.add_argument("baseline", type=Path, help="Trusted pre-upgrade openvaas binary")
    parser.add_argument("candidate", type=Path, help="Trusted new openvaas binary")
    with tempfile.TemporaryDirectory(prefix="openvaas-upgrade-") as scratch:
        try:
            rehearse(parser.parse_args(), Path(scratch))
        except ApiError as error:
            raise SystemExit(f"API {error.code} · HTTP {error.http_status} · RequestId {error.request_id}") from None
