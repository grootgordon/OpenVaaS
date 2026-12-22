"""Core of the OpenVaaS Python SDK: credentials, V1 signing, retries,
errors, parameter flattening and callback verification.

Credentials and the endpoint come from the constructor or from the
environment: OPENVAAS_ACCESS_KEY_ID, OPENVAAS_ACCESS_KEY_SECRET,
OPENVAAS_MPS_ENDPOINT, OPENVAAS_VOD_ENDPOINT.
"""

import base64
import hashlib
import hmac
import http.client
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

DEFAULT_VERSION = "2014-06-18"
DEFAULT_ENDPOINT = "http://127.0.0.1:8090"
USER_AGENT = "openvaas-sdk-python/1.0"


class ApiError(Exception):
    """An error returned by the API (or a transport failure)."""

    def __init__(self, code, message, request_id="", http_status=0, retry_after=0):
        super().__init__("%s: %s (request %s, http %d)" % (code, message, request_id, http_status))
        self.code = code
        self.message = message
        self.request_id = request_id
        self.http_status = http_status
        self.retry_after = retry_after

    @property
    def throttled(self):
        return self.http_status == 429


def percent_encode(s):
    """Alibaba Cloud percentEncode: RFC 3986, space as %20, '*' as %2A."""
    return urllib.parse.quote(str(s), safe="-_.~")


def sign(method, params, secret):
    """V1 signature: base64(HMAC-SHA1(secret + '&', string to sign))."""
    canonical = "&".join(
        "%s=%s" % (percent_encode(k), percent_encode(params[k]))
        for k in sorted(k for k in params if k != "Signature")
    )
    string_to_sign = "%s&%s&%s" % (method, percent_encode("/"), percent_encode(canonical))
    digest = hmac.new((secret + "&").encode(), string_to_sign.encode(), hashlib.sha1).digest()
    return base64.b64encode(digest).decode()


def _scalar(value):
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, (dict, list, tuple)):
        return json.dumps(value, separators=(",", ":"), ensure_ascii=False)
    if isinstance(value, float):
        return repr(value)
    return str(value)


def flatten(params, indexed=()):
    """Turn request parameters into form fields: objects and arrays are
    sent as JSON strings, parameters named in `indexed` as Name.1, Name.2,
    ... and None values are left out."""
    out = {}
    for key, value in params.items():
        if value is None:
            continue
        if key in indexed and isinstance(value, (list, tuple)):
            for i, item in enumerate(value, 1):
                out["%s.%d" % (key, i)] = _scalar(item)
        else:
            out[key] = _scalar(value)
    return out


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class RpcClient:
    """Shared transport for the service clients."""

    ENDPOINT_ENV = "OPENVAAS_MPS_ENDPOINT"
    ENDPOINT = DEFAULT_ENDPOINT
    VERSION = DEFAULT_VERSION

    #: action name -> parameters sent as Name.1, Name.2, ...
    INDEXED = {}

    def __init__(self, access_key_id=None, access_key_secret=None, endpoint=None,
                 version=None, timeout=30, max_retries=3):
        self.access_key_id = access_key_id or os.environ.get("OPENVAAS_ACCESS_KEY_ID", "")
        self.access_key_secret = access_key_secret or os.environ.get("OPENVAAS_ACCESS_KEY_SECRET", "")
        self.endpoint = (endpoint or os.environ.get(self.ENDPOINT_ENV) or self.ENDPOINT).rstrip("/")
        self.version = version or self.VERSION
        self.timeout = timeout
        self.max_retries = max_retries
        self._http = urllib.request.build_opener(_NoRedirect)

    def call(self, action, params=None, **extra):
        """Invoke one action. Extra wire fields use their original API spelling."""
        fields = dict(params or {})
        for key, value in extra.items():
            if not key[:1].isupper() or key in {
                "Action", "Version", "Format", "AccessKeyId", "AccessKeySecret",
                "Timestamp", "Signature", "SignatureMethod", "SignatureVersion", "SignatureNonce",
            }:
                raise TypeError("unexpected argument: " + key)
            if fields.get(key) is not None:
                raise TypeError("duplicate field: " + key)
            fields[key] = value
        values = flatten(fields, self.INDEXED.get(action, ()))
        values.update({
            "Action": action,
            "Version": self.version,
            "Format": "JSON",
            "AccessKeyId": self.access_key_id,
            "SignatureMethod": "HMAC-SHA1",
            "SignatureVersion": "1.0",
        })
        safe = action.startswith(("List", "Get", "Search", "Query", "Describe")) or (
            self.version == "2014-06-18" and action.startswith("Submit") and values.get("ClientRequestId")
        )
        attempt = 0
        while True:
            values["SignatureNonce"] = uuid.uuid4().hex
            values["Timestamp"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
            values["Signature"] = sign("POST", values, self.access_key_secret)
            body = urllib.parse.urlencode(values).encode()
            request = urllib.request.Request(self.endpoint + "/", data=body, method="POST")
            request.add_header("Content-Type", "application/x-www-form-urlencoded")
            request.add_header("Accept", "application/json")
            request.add_header("User-Agent", USER_AGENT)
            try:
                with self._http.open(request, timeout=self.timeout) as response:
                    try:
                        payload = json.loads(response.read())
                    except ValueError:
                        raise ApiError("InvalidResponse", "Expected a JSON object", http_status=response.status) from None
                    if not isinstance(payload, dict):
                        raise ApiError("InvalidResponse", "Expected a JSON object", http_status=response.status)
                    return payload
            except urllib.error.HTTPError as exc:
                raw = exc.read().decode(errors="replace")
                try:
                    payload = json.loads(raw)
                    if not isinstance(payload, dict):
                        raise ValueError("invalid error body")
                except ValueError:
                    payload = {"Code": "InternalError", "Message": "Unexpected HTTP response"}
                retry_after = exc.headers.get("Retry-After") or ""
                error = ApiError(payload.get("Code", "InternalError"), payload.get("Message", ""),
                                payload.get("RequestId", ""), exc.code,
                                int(retry_after) if retry_after.isdecimal() else 0)
                retryable = exc.code == 429 or (safe and exc.code >= 500)
            except (urllib.error.URLError, OSError, http.client.HTTPException):
                error = ApiError("ServiceUnavailable", "API request failed", "", 503)
                retryable = safe
            if not retryable or attempt >= self.max_retries:
                raise error
            wait = error.retry_after if error.retry_after > 0 else 0.2 * (2 ** attempt)
            time.sleep(wait)
            attempt += 1


class Client(RpcClient):
    """MPS base client, including the job polling helper."""

    def wait_job(self, job_id, interval=2.0, timeout=1800.0):
        """Poll QueryJob until the job reaches a terminal state."""
        deadline = time.time() + timeout
        while True:
            job = self.call("QueryJob", {"JobId": job_id})["Job"]
            if job["State"] in ("Success", "Fail", "Canceled"):
                return job
            if time.time() >= deadline:
                raise ApiError("Timeout", "job %s did not finish in time" % job_id)
            time.sleep(interval)


def verify_callback(headers, body, secret, max_skew=300):
    """Verify an OpenMPS or OpenVOD callback: hex(HMAC-SHA1(secret, timestamp + "\\n" + body)),
    with a tolerance on the timestamp. `headers` is any mapping with
    case-insensitive lookup (for example http.client.HTTPMessage or a dict
    with the exact header names)."""
    if not secret:
        return False

    def get(name):
        if hasattr(headers, "get"):
            value = headers.get(name)
            if value is None:
                value = headers.get(name.lower())
            return value or ""
        return ""

    timestamp = get("X-OpenVaaS-Timestamp")
    signature = get("X-OpenVaaS-Signature")
    try:
        skew = abs(time.time() - int(timestamp))
    except (TypeError, ValueError):
        return False
    if skew > max_skew or not signature.isascii():
        return False
    if isinstance(body, str):
        body = body.encode()
    expected = hmac.new(secret.encode(), timestamp.encode() + b"\n" + body, hashlib.sha1).hexdigest()
    return hmac.compare_digest(expected, signature.lower())
