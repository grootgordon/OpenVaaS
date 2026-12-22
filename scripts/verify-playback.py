"""Check signed HLS via the local edge without printing temporary URLs."""

import http.client
import json
import sys
import time
from urllib.parse import urljoin, urlsplit


def fetch(url, signed=True):
    address = urlsplit(url)
    if address.scheme != "http" or not address.netloc or not address.query:
        raise SystemExit("Expected a signed local HTTP URL")
    # Route the test to loopback even without wildcard DNS for the play domain.
    connection = http.client.HTTPConnection("127.0.0.1", address.port or 80, timeout=10)
    try:
        target = address.path + ("?" + address.query if signed else "")
        connection.request("GET", target, headers={"Host": address.netloc})
        response = connection.getresponse()
        return response.status, response.getheader("X-Cache"), response.read()
    finally:
        connection.close()


def child(parent, playlist):
    for line in playlist.decode("utf-8").splitlines():
        if line.strip() and not line.startswith("#"):
            return urljoin(parent, line.strip())
    raise SystemExit("Empty playlist")


def main():
    streams = json.load(sys.stdin)["PlayInfoList"]
    master = next((s["MasterPlayURL"] for s in streams if s.get("MasterPlayURL")), None)
    if not master:
        raise SystemExit("Select a template group with HLS renditions")
    # A new edge may need a sync cycle to discover the provisioned domain.
    deadline = time.monotonic() + 30
    while True:
        status, _, playlist = fetch(master)
        if status == 200:
            break
        if time.monotonic() > deadline:
            raise SystemExit(f"Master playlist returned HTTP {status}")
        time.sleep(0.5)
    if b"#EXT-X-STREAM-INF" not in playlist:
        raise SystemExit("Master playlist has no variants")
    variant = child(master, playlist)
    status, _, media = fetch(variant)
    if status != 200 or b"#EXTINF" not in media:
        raise SystemExit(f"Invalid media playlist (HTTP {status})")
    segment = child(variant, media)
    status, _, data = fetch(segment)
    if status != 200 or not data:
        raise SystemExit(f"Missing first media segment (HTTP {status})")
    status, cache, repeated = fetch(segment)
    if status != 200 or cache != "HIT" or repeated != data:
        raise SystemExit(f"Second request returned HTTP {status}, cache {cache}")
    for url in (master, variant, segment):
        if fetch(url, signed=False)[0] != 403:
            raise SystemExit("Unsigned request did not return HTTP 403")
    print(f"    OK · {len(streams)} renditions · HLS segment {len(data)} bytes · cache HIT · unsigned HTTP 403")


if __name__ == "__main__":
    main()
