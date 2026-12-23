"""Stream local files with short-lived OpenVOD upload tickets."""

import base64
import http.client
import json
import os
import urllib.parse

from .core import ApiError


def upload_file(ticket, path, timeout=300):
    """Upload a file using a trusted CreateUpload* or RefreshUploadVideo response."""
    dst = json.loads(base64.b64decode(ticket["UploadAddress"]))
    auth = json.loads(base64.b64decode(ticket["UploadAuth"]))
    endpoint = urllib.parse.urlsplit(dst["Endpoint"])
    if (endpoint.scheme not in ("http", "https") or not endpoint.hostname or endpoint.username is not None
            or endpoint.query or endpoint.fragment or not auth.get("UploadToken")
            or dst["Kind"] not in ("video", "image", "attached") or not dst["Id"]
            or dst["Kind"] != auth["Kind"] or dst["Id"] != auth["Id"]):
        raise ValueError("invalid upload ticket")
    transport = http.client.HTTPSConnection if endpoint.scheme == "https" else http.client.HTTPConnection
    conn = transport(endpoint.hostname, endpoint.port, timeout=timeout)
    target = endpoint.path.rstrip("/") + "/" + dst["Kind"] + "/" + urllib.parse.quote(dst["Id"], safe="")
    try:
        with open(path, "rb") as src:
            conn.request("PUT", target, src, {
                "Content-Length": str(os.fstat(src.fileno()).st_size),
                "Content-Type": "application/octet-stream",
                "X-Upload-Token": auth["UploadToken"],
            })
        response = conn.getresponse()
        body = response.read(1 << 20)
        try:
            result = json.loads(body)
        except ValueError:
            raise ApiError("UploadFailed", "invalid gateway response", http_status=response.status) from None
        if response.status != 200 or result.get("Status") != "Completed" or result.get("Id") != dst["Id"]:
            raise ApiError(result.get("Code", "UploadFailed"), result.get("Message", "incomplete upload"),
                           result.get("RequestId", ""), response.status)
        return result
    finally:
        conn.close()
