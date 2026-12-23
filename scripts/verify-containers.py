"""Exercise the deployment image in a disposable local Docker Compose project."""

import argparse
import base64
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[1]


def test_env():
    # Never inherit a real storage endpoint, DSN, credential or Compose profile.
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("COMPOSE_", "OPENVAAS_", "OPENVOD_", "OPENMPS_"))}
    db_secret = secrets.token_hex(24)
    env.update({
        "OPENVAAS_BIND_HOST": "127.0.0.1",
        "OPENVAAS_DB_DRIVER": "mysql",
        "OPENVAAS_MYSQL_ROOT_PASSWORD": secrets.token_hex(24),
        "OPENVAAS_MYSQL_USER": "openvaas",
        "OPENVAAS_MYSQL_PASSWORD": db_secret,
        "OPENVAAS_MYSQL_DSN": f"openvaas:{db_secret}@tcp(mysql:3306)/openvaas",
        "OPENVAAS_S3_ACCESS_KEY": secrets.token_hex(10),
        "OPENVAAS_S3_SECRET_KEY": secrets.token_hex(20),
        "OPENVAAS_DEMO_ENABLED": "false",
        "OPENVAAS_DISPATCH_MODE": "queue",
        "OPENVAAS_MASTER_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
        "OPENVAAS_ROOT_AK": "openvaas-acceptance",
        "OPENVAAS_ROOT_SK": secrets.token_hex(24),
        "OPENMPS_SERVICE_SK": secrets.token_hex(24),
        "OPENVAAS_INTERNAL_TOKEN": secrets.token_hex(24),
        "OPENMPS_CALLBACK_SECRET": secrets.token_hex(24),
        "OPENVOD_PUBLIC_ENDPOINT": "http://127.0.0.1:8080",
        "PYTHONPATH": str(ROOT / "sdk/python"),
    })
    return env


def check_host(env):
    host = env.get("DOCKER_HOST") or subprocess.check_output(
        ["docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}"],
        env=env, text=True,
    ).strip()
    if not host.startswith(("unix://", "npipe://")):
        raise SystemExit("Use a local Docker context. The client connects to loopback ports.")
    for port in (3306, 6379, 9000, 9001, 8080, 8090, 8082):
        with socket.socket() as sock:
            try:
                sock.bind(("127.0.0.1", port))
            except OSError:
                raise SystemExit(f"Local port {port} is already in use") from None


def verify(work, check_only):
    project = "openvaas-check-" + secrets.token_hex(6)
    env = test_env()
    # Supplying an empty file prevents implicit reads of a developer's .env.
    empty = work / "empty.env"
    empty.touch()
    command = ["docker", "compose"] if shutil.which("docker") else ["docker-compose"]
    compose = [*command, "--env-file", str(empty), "-p", project, "-f"]

    def run(*args, **kwargs):
        return subprocess.run(args, env=env, cwd=ROOT, check=True, **kwargs)

    for manifest in ("deploy/quickstart.yaml", "deploy/docker-compose.yaml"):
        run(*compose, manifest, "config", "--quiet")
    if check_only:
        print("OK: Compose configuration")
        return
    check_host(env)
    stack = compose + ["deploy/docker-compose.yaml"]
    cli, sample = work / "ovaas", work / "sample.mp4"
    run("go", "build", "-o", str(cli), "./cmd/ovaas")
    run("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
        "testsrc=size=640x360:rate=25:duration=4", "-f", "lavfi", "-i", "sine=duration=4",
        "-pix_fmt", "yuv420p", "-c:v", "libx264", "-c:a", "aac", "-shortest", str(sample))
    print(f"==> disposable Compose project {project}", flush=True)
    try:
        run(*stack, "up", "--build", "--wait", "--wait-timeout", "240", "--scale", "mps-worker=2")
        workers = run(*stack, "ps", "-q", "mps-worker", capture_output=True, text=True)
        if len(workers.stdout.split()) != 2:
            raise SystemExit("Expected two running MPS workers")
        run(sys.executable, "scripts/verify-accounts.py", str(cli), str(sample), "8080", "8090")
    finally:
        run(*stack, "down", "--volumes", "--remove-orphans")
    print("OK: container delivery checks")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Validate both manifests without starting containers")
    args = parser.parse_args()
    if not shutil.which("docker") and not (args.check and shutil.which("docker-compose")):
        raise SystemExit("Docker CLI with Compose v2 is required on the deployment host")
    with tempfile.TemporaryDirectory(prefix="openvaas-containers-") as scratch:
        verify(Path(scratch), args.check)
