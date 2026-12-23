# <img src="web/console/static/openvaas.svg" width="36" alt=""> OpenVaaS

[简体中文](README.md) · [Quickstart](#quickstart) · [Integrate](#integrate) · [For agents](#for-agents) · [Evaluate](#evaluate-a-deployment) · [Docs](docs/README.md)

[![MIT License](https://img.shields.io/badge/license-MIT-2563eb.svg)](LICENSE)
[![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00add8.svg)](go.mod)
[![OpenAPI 3.0.3](https://img.shields.io/badge/OpenAPI-3.0.3-16865c.svg)](docs/openapi/vod.openapi.json)
[![Go, Java, Python, TypeScript SDKs](https://img.shields.io/badge/SDK-Go%20%7C%20Java%20%7C%20Python%20%7C%20TypeScript-475569.svg)](docs/api/SDK.md)

**OpenVaaS is a self-hosted video-on-demand platform written in Go.** Upload an MP4, manage it by `VideoId`, generate multiple renditions and give authorized viewers short-lived playback credentials. Media stays in your storage and FFmpeg runs on your machines.

[![OpenVaaS architecture. OpenVOD manages uploads and submits signed jobs to OpenMPS. Workers also process standalone jobs against media storage. Players request signed HLS from Edge.](docs/assets/openvaas-architecture.png)](docs/assets/openvaas-architecture.png)

- **Build a video library** with [OpenVOD](docs/api/API-VOD.md). Resume multipart uploads, import URLs, organize assets, create covers, transcode and authorize playback.
- **Process existing files** with [OpenMPS](docs/api/API-MPS.md). Deploy it independently to transcode, take snapshots, watermark or run workflows against objects in registered buckets.
- **Deliver video** with [OpenVaaS Edge](docs/api/API-VOD.md#cdn-域名). It checks signatures on HLS playlists and segments, supports byte ranges, and handles cache purges and prefetches.

## Quickstart

Install Go 1.26+, Make and FFmpeg 5+ with `ffprobe`, `libx264` and `aac`. The binary embeds the console. SQLite databases and media files live under `./data` by default.

**Terminal 1** — Start the services and leave them running.

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

**Terminal 2** — Run the demo from the same repository root with Python 3 installed. Each run adds a six-second clip to the target account.

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

Look for `task: success`, `cache HIT` and `unsigned HTTP 403`. The script checks the HLS master playlist, a variant and the first segment. It fetches the segment again to verify caching and removes signatures to verify access denial.

<details>
<summary>Try the console with Docker Compose</summary>

From the repository root, start a single container in place of `make run`. It binds ports 8080, 8090 and 8082 on loopback and stores data in a named volume.

```sh
docker compose -f deploy/quickstart.yaml up --build
```

Upload your own MP4 as described below. Run `docker compose -f deploy/quickstart.yaml down` to remove the container and keep the volume.

</details>

> [!WARNING]
> The local demo uses public credentials. The access key ID is `openvaas-demo` and the secret is `openvaas-demo-secret`. Keep the demo off the public internet. Follow the [delivery checklist](docs/ops/VOD-DELIVERY.md) to provision separate accounts and keys.

### Console

Open the [VOD console](http://127.0.0.1:8080/console/). Use the globe menu to select **English** and sign in with the demo credentials. Open **Videos** → **OpenVaaS demo** to try adaptive playback or a single rendition. To try your own MP4, select **Upload video** and the `standard` template group. Track processing in the [MPS console](http://127.0.0.1:8090/console/).

| [Video library](docs/ops/CONSOLE.md#点播工作流) | [Playback preview](docs/api/API-VOD.md#播放) |
|:---:|:---:|
| [![Filter videos by category and status](docs/assets/vod-library.png)](docs/assets/vod-library.png) | [![View covers, snapshots and individual renditions](docs/assets/vod-playback.png)](docs/assets/vod-playback.png) |

[VOD dashboard](docs/assets/vod-overview.png) · [MPS dashboard](docs/assets/mps-overview.png) · [Console guide](docs/ops/CONSOLE.md) (Chinese)

## Integrate

Keep signing keys on your backend. The service derives the account from the signing key, so ordinary calls omit `TenantId` and `UserId`. Authorize viewers in your application and give browsers only short-lived upload or playback credentials.

Query the local demo with the CLI, then supply your own `movie.mp4` to the [Python example](examples/vod/upload.py).

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

The example finds the account's default template group, calls `CreateUploadVideo` for a `VideoId`, streams the file, polls `ListTranscodeTask` and lists renditions with `GetPlayInfo`. Omit `TemplateGroupId` to upload and probe only. See [resumable uploads](docs/api/API-VOD.md#上传) and [playback authorization](docs/api/API-VOD.md#playauth-与播放器).

The [server SDK guide](docs/api/SDK.md) covers [Go](sdk/go), [Java](sdk/java), [Python](sdk/python) and [TypeScript](sdk/typescript), including error handling and callback verification. Run `make sdk-build` to build packages under `bin/sdk/`.

### For agents

Start with [llms.txt](llms.txt), the [Agent Guide](docs/api/AGENT-GUIDE.md) and the [action index](docs/api/API-ACTIONS.md). Read [AGENTS.md](AGENTS.md) before changing the repository.

| Task | API and first query | Offline contract |
|---|---|---|
| Manage videos by `VideoId` | [VOD](docs/api/API-VOD-REFERENCE.md) · `GetVodOverview` | [VOD OpenAPI](docs/openapi/vod.openapi.json) |
| Process objects in a bucket | [MPS](docs/api/API-MPS-REFERENCE.md) · `ListBuckets` | [MPS OpenAPI](docs/openapi/mps.openapi.json) |
| Manage your own keys | [Identity](docs/api/API-Identity-REFERENCE.md) · `ListAccessKeys` | [Identity OpenAPI](docs/openapi/identity.openapi.json) |
| Administer accounts with explicit authority | [Admin](docs/api/API-Admin-REFERENCE.md) · `ListUsers` | [Admin OpenAPI](docs/openapi/admin.openapi.json) |

Choose between identically named actions by input. For example, `SubmitSnapshotJob` takes a `VideoId` in VOD and an input object plus snapshot configuration in MPS.

Prefer the deployed catalog and contracts when they differ from this checkout. These discovery calls need no credentials and save the schemas in a temporary directory. Change the VOD port to `8090` for MPS.

```sh
base=http://127.0.0.1:8080
specs=$(mktemp -d)
curl -fsS "$base/healthz"
curl -fsS "$base/api/actions"
curl -fsS "$base/api/openapi.json" -o "$specs/service.openapi.json"
curl -fsS "$base/api/identity.openapi.json" -o "$specs/identity.openapi.json"
```

Use a `readonly` key for exploration. SDKs send [V1-signed forms](docs/api/API-MPS.md#协议与签名) to `POST /` by default. After a write timeout, check resource state before retrying.

## Evaluate a deployment

OpenVaaS fits course platforms, enterprise libraries and on-demand services that need control of media storage and viewer access. When moving from a managed service such as Alibaba Cloud VOD or Tencent Cloud VOD, budget for API, authentication and playback domain changes. Operators supply the distribution network. Global CDN coverage, live streaming, commercial DRM, moderation and billing require separate services.

| Decision | Evidence to collect in a pilot |
|---|---|
| Can business units share an installation? | Use two accounts to test private bucket isolation, cross-account denial, read-only access, key rotation and suspension. See the [acceptance checks](docs/ops/VOD-DELIVERY.md#验收记录). |
| What will it cost to run? | Measure compute per rendition, source and output storage, cache hit rate and egress with representative media. Include operations staffing. The [single-worker benchmark](docs/ops/BENCHMARK.md) applies to the documented setup. |
| Can the team recover from failure? | Restore databases, objects, the master key and configuration together. Verify playback of old videos and new uploads. See the [rollback guide](docs/ops/VOD-DELIVERY.md#升级和回退). |

### Deployment and development

Run one process locally or deploy services separately. OpenVOD submits jobs through the signed OpenMPS API, verifies callbacks and reconciles unfinished work. Each service owns its business tables. The database stores job state. Optional Redis queues carry only job IDs. FFmpeg workers scale independently.

Start with one VOD instance. Test session affinity and concurrent background jobs before adding replicas. Verify HTTPS, load, alerts and rollback on the target network and domains before opening access.

[Architecture](docs/design/ARCHITECTURE.md) · [Deployment](docs/ops/DEPLOY.md) · [S3 compatibility](docs/ops/S3-COMPAT.md) · [Operations](docs/ops/OPERATIONS.md) · [Outstanding checks](TODO.md)

## Contributing

Read the [development rules](AGENTS.md), [requirements](docs/requirements/README.md) and [architecture decisions](docs/adr/README.md). Run `make gen` after public contract changes and `make console` after console or embedded contract changes. Run `make test`, `make vet` and `make docs-check` before committing, plus `make sdk-smoke` for SDK changes.

Include reproduction steps and a sanitized `RequestId` when [reporting issues](https://github.com/grootgordon/OpenVaaS/issues). Omit keys, upload credentials, signed URLs and private media.

[Project license (MIT)](LICENSE) · [SDK packaging and licensing](docs/api/SDK.md#本地打包)
