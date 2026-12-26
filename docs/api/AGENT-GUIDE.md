# OpenVaaS integration guide for agents

OpenVaaS is an MIT-licensed, self-hosted video cloud. A typical integration turns a local file into a `VideoId` and a set of authorized HLS streams. Start with the API of the service that owns the resource.

## Choose a service

| Goal | Client and API version | First call | Machine-readable contract |
|---|---|---|---|
| Upload, organize, process or play a managed asset | `VodClient` · `2017-03-21` · port 8080 | `GetVodOverview` | [OpenAPI](../openapi/vod.openapi.json) · [Types](../contract/vod.json) |
| Process a file already in a registered bucket | `MpsClient` · `2014-06-18` · port 8090 | `ListBuckets` | [OpenAPI](../openapi/mps.openapi.json) · [Types](../contract/mps.json) |
| Manage the signing account's keys | `IdentityClient` · `2015-05-01` · either API | `ListAccessKeys` | [OpenAPI](../openapi/identity.openapi.json) |
| Provision other accounts under administrator authority | `AdminClient` · `2015-05-01` · either API | `ListUsers` | [OpenAPI](../openapi/admin.openapi.json) |
| Deliver a video to an authorized viewer | Edge · port 8082 | Use the exact URLs returned by VOD | [Playback guide](API-VOD.md#播放) |

`SubmitSnapshotJob` exists in both VOD and MPS. VOD takes a `VideoId`. MPS takes an input object and a snapshot configuration. VOD tracks the corresponding MPS task internally. Keep their identifiers and credentials separate.

## Explore with no credentials

Use the target deployment's actual base URL. For a fresh local checkout with Go, Make, FFmpeg, ffprobe and OpenResty (`make openresty` builds the Edge data plane into the repository), run `make run` in one terminal. The [quickstart](../../README.md#quickstart) covers the local demo credentials and Docker option.

```sh
VOD=http://127.0.0.1:8080
curl -fsS "$VOD/healthz"
curl -fsS "$VOD/api/actions" | python3 -c '
import json, sys
for a in json.load(sys.stdin)["Actions"]:
    print(a["Version"], a["Scope"], a["Name"])'
curl -fsS "$VOD/api/openapi.json" | python3 -c '
import json, sys
op = json.load(sys.stdin)["paths"]["/CreateUploadVideo"]["post"]
print(op["x-openvaas-version"], op["x-openvaas-scope"])
print(op["requestBody"]["content"]["application/x-www-form-urlencoded"]["schema"]["required"])'
```

The catalog contains registered user operations, including self-service keys. `/api/openapi.json` describes the service, and `/api/identity.openapi.json` describes keys. Check the catalog for optional actions such as `DescribeOperationLogs` when auditing is disabled. The administrator contract is maintained separately. A worker without the MPS API role exposes health and metrics only.

Run `make sdk-build` when you need an installable local SDK under `bin/sdk/`. For offline discovery use [llms.txt](../../llms.txt), the [action index](API-ACTIONS.md), the schemas above and the [generated SDKs](../../sdk). A release branch can differ from the deployed binary.

## Authenticate and inspect safely

- Use authorized server-side credentials from `OPENVAAS_ACCESS_KEY_ID` and `OPENVAAS_ACCESS_KEY_SECRET`. Keep them out of code, tool arguments, logs, screenshots, browser storage and chat. Use a `readonly` key for exploration. Read-only responses can still contain temporary media URLs.
- The signing key determines the account. Omit `TenantId` and `UserId` on ordinary calls. Use administrator credentials only for expressly authorized control-plane actions. Keep the VOD service key private to the VOD backend.
- The SDKs read `OPENVAAS_VOD_ENDPOINT` and `OPENVAAS_MPS_ENDPOINT`. The CLI uses `OPENVAAS_ENDPOINT` for VOD and `OPENVAAS_MPS_ENDPOINT` for `ovaas mps`. Set the endpoint explicitly for identity and admin calls when targeting VOD.
- SDKs sign URL-encoded forms sent to `POST /`. `POST /{Action}` also accepts the signed form. Use the canonical path `/` for the V1 string to sign, include one matching `Action`, use a fresh timestamp and nonce per request, and send `Signature` once. Keep the secret local. Prefer the [SDK](SDK.md) over constructing signatures.
- `x-openvaas-scope` indicates read or write access. `x-openvaas-auth` identifies the principal class. Server-side authorization and resource ownership determine the result. Respect the user's scope before uploading, creating credentials, changing a domain, retrying a callback or deleting data.

With read credentials set, this query prints only a count and request ID.

```sh
PYTHONPATH=sdk/python python3 - <<'PY'
from openvaas import VodClient
result = VodClient().get_vod_overview()
print(result["VideoCount"], result["RequestId"])
PY
```

## Complete a video workflow

For a disposable local instance, `make demo` generates a sample and checks signed edge playback. For an authorized local media file, run the [Python example](../../examples/vod/upload.py).

```sh
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

| Step | Operation | What to preserve or verify |
|---|---|---|
| Select processing | `ListTranscodeTemplateGroups` | Use the desired `TranscodeTemplateGroupId` as `TemplateGroupId`. IDs vary by account. |
| Register | `CreateUploadVideo` | Give `FileName`, optional `FileSize` and template group. Persist `VideoId`. Omit the group for upload and probe only. |
| Transfer | SDK upload helper | Send the file to the trusted ticket's destination using `X-Upload-Token`. Never log `UploadAddress` or `UploadAuth`. |
| Recover an interrupted upload | `GetVideoInfo` then `RefreshUploadVideo` | Only refresh a pending upload, using the same `VideoId`. The old ticket becomes invalid. For [multipart uploads](API-VOD.md#中断后续传), skip an entry in `UploadedParts` only when its `Size` and `SHA256` match the same local slice. Inspect state after a lost response. |
| Follow processing | `ListTranscodeTask` with `VideoId`, then `GetTranscodeTask` with `TaskId` | Allow a short delay before the task appears. Poll with a deadline or verify callbacks. Terminal VOD task statuses are `success`, `fail` and `canceled`. |
| Request processing later | `SubmitTranscodeJobs` | Use this when needed for an existing asset. Check existing tasks first to avoid duplicate work. |
| Create a cover | `SubmitSnapshotJob` then `ListSnapshotJob` | Use `Count=1` and `CoverSnapshot=true` for a cover. Keep the snapshot job ID. |
| Play | `GetPlayInfo` or `GetVideoPlayAuth` | Authorize the viewer in your backend first. Use `MasterPlayURL` for adaptive HLS when supplied. Pass PlayAuth to `/play#playauth=…` only for the intended viewer. |
| Observe | `ListURLUploadJobs`, `ListVodCallbacks`, `DescribeOperationLogs` | Correlate by resource IDs, event IDs and `RequestId`. Avoid storing source query strings or signed responses. |

A URL import uses `UploadMediaByURL` followed by `GetURLUploadInfo`. Use trusted HTTP(S) sources allowed by the operator. Pull history omits source credentials. For callbacks, verify the original bytes and timestamp using the SDK, deduplicate by event `RequestId`, and acknowledge after durable processing. `RetryVodCallback` targets a failed delivery and keeps its event ID.

## Handle errors

| Signal | Next check |
|---|---|
| HTTP 400 | Check the target action's request fields, array encoding, API version, timestamp and nonce. |
| HTTP 403 | Check key status, account and scope. For playback, obtain a new short-lived URL and preserve its host, path and query. |
| HTTP 404 | Check the resource ID against the signing account, the correct service and its action catalog. |
| HTTP 429 | Honor `Retry-After`. Use bounded backoff. |
| Timeout or 5xx after a write | Query the affected resource before retrying. Reuse the same `ClientRequestId` for MPS submissions that support it. An ambiguous VOD write can already have committed. |
| Video exists but no streams | Inspect the template group, `ListTranscodeTask`, worker health, callback delivery and reconciliation. |

Report the service, action, sanitized resource ID, HTTP status, error code and `RequestId`. Leave credentials, callback bodies and signed playback links out of reports. See the [delivery checklist](../ops/VOD-DELIVERY.md) and [operations guide](../ops/OPERATIONS.md).

## Change the repository

Read [AGENTS.md](../../AGENTS.md) and the [documentation hub](../README.md). Edit Go request and response definitions and registrations, run `make gen`, then `make console` for embedded contract changes. Check generated files, tests and documentation together. The [requirements](../requirements/README.md) map product behavior to executable tests.
