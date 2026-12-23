"""SDK smoke test for Python: create a pipeline with a callback, submit a
media information job, wait for the signed callback (verified with the
SDK) and poll the job.

    OPENVAAS_MPS_ENDPOINT=http://127.0.0.1:8090 \
    OPENVAAS_ACCESS_KEY_ID=openvaas-demo OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret \
    python3 smoke.py
"""

import json
import os
import queue
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from openvaas import AdminClient, IdentityClient, ApiError, MpsClient, VodClient, verify_callback, upload_file  # noqa: E402

SECRET = "smoke-secret"
callbacks = queue.Queue()


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        if not verify_callback(self.headers, body, SECRET):
            self.send_response(403)
            self.end_headers()
            return
        callbacks.put(body)
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


def main():
    client = MpsClient()
    if os.environ.get("OPENVAAS_VOD_ENDPOINT"):
        vod = VodClient()
        ticket = vod.create_upload_video(file_name="python.mp4")
        if not ticket.get("RequestId"):
            raise SystemExit("FAIL: missing RequestId")
        video_id = ticket["VideoId"]
        if os.environ.get("OPENVAAS_SMOKE_VIDEO"):
            upload_file(ticket, os.environ["OPENVAAS_SMOKE_VIDEO"])
            for service in ("MPS", "VOD"):
                endpoint = os.environ["OPENVAAS_" + service + "_ENDPOINT"]
                identity = IdentityClient(endpoint=endpoint)
                admin = AdminClient(os.environ["OPENVAAS_SMOKE_ADMIN_ID"],
                                    os.environ["OPENVAAS_SMOKE_ADMIN_SECRET"], endpoint=endpoint)
                key = identity.create_access_key(name="python-smoke", scope="readonly")["AccessKey"]
                keys = admin.list_access_keys(user_id=key["UserId"])["AccessKeys"]
                if len(keys) < 2 or any(k.get("AccessKeySecret") for k in keys):
                    raise SystemExit("FAIL: key listing")
                reader = VodClient(key["AccessKeyId"], key["AccessKeySecret"])
                reader.get_video_info(video_id=video_id)
                try:
                    reader.delete_video(video_id=video_id)
                except ApiError as err:
                    if err.http_status != 403:
                        raise
                else:
                    raise SystemExit("FAIL: readonly key allowed delete")
                identity.delete_access_key(target_access_key_id=key["AccessKeyId"])
            if not vod.get_play_info(video_id=video_id)["PlayInfoList"][0]["PlayURL"]:
                raise SystemExit("FAIL: no playback URL")
        if vod.get_video_infos(video_ids=[video_id])["VideoList"][0]["VideoId"] != video_id:
            raise SystemExit("FAIL: VOD batch mismatch")
        vod.delete_video(video_id=video_id)
    bucket = os.environ.get("OPENVAAS_SMOKE_BUCKET", "mps-1001")
    obj = os.environ.get("OPENVAAS_SMOKE_OBJECT", "input/sample.mp4")

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    url = "http://127.0.0.1:%d/callback" % server.server_address[1]

    pipeline = client.add_pipeline(
        name="sdk-smoke-python-%d" % time.time_ns(),
        notify_config={"Type": "Webhook", "URL": url, "Secret": SECRET, "Events": ["MediaInfoComplete"]},
    )["Pipeline"]

    job_id = client.submit_media_info_job(
        input={"Bucket": bucket, "Object": obj}, pipeline_id=int(pipeline["PipelineId"]),
    )["Job"]["JobId"]

    try:
        body = callbacks.get(timeout=60)
    except queue.Empty:
        raise SystemExit("FAIL: no callback for job %s" % job_id)
    event = json.loads(body)["Events"][0]
    if event["EventType"] != "MediaInfoComplete" or event["JobId"] != job_id or event["State"] != "Success":
        raise SystemExit("FAIL: unexpected callback event: %r" % event)

    job = client.wait_job(job_id, interval=0.2)
    if job["State"] != "Success" or not job.get("MediaInfo"):
        raise SystemExit("FAIL: job %s: state %s" % (job_id, job["State"]))
    server.shutdown()
    print("OK: submit -> query -> callback (signature verified)")


if __name__ == "__main__":
    main()
