<p align="center">
  <img src="web/console/static/openvaas.svg" width="72" alt="OpenVaaS logo">
</p>

<h1 align="center">OpenVaaS</h1>

<p align="center">
  <strong>An open-source alternative to cloud video on demand (VOD) and media processing services (MPS)</strong><br>
  Self-hosted deployment · FFmpeg transcoding · Signed HLS playback · Agent-ready API
</p>

<p align="center">
  <a href="go.mod"><img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-008eac?logo=go&amp;logoColor=white"></a>
  <a href="docs/api/API-MPS.md"><img alt="FFmpeg 5+" src="https://img.shields.io/badge/FFmpeg-5%2B-168246?logo=ffmpeg&amp;logoColor=white"></a>
  <a href="web/console/package.json"><img alt="React 19" src="https://img.shields.io/badge/React-19-087ea4?logo=react&amp;logoColor=61dafb"></a>
  <a href="docs/ops/CONSOLE.md#前端开发"><img alt="Ant Design 6" src="https://img.shields.io/badge/Ant%20Design-6-1677ff?logo=antdesign&amp;logoColor=white"></a>
  <a href="docs/openapi/vod.openapi.json"><img alt="OpenAPI 3.0.3" src="https://img.shields.io/badge/OpenAPI-3.0.3-54842f?logo=openapiinitiative&amp;logoColor=white"></a>
  <a href="llms.txt"><img alt="llms.txt" src="https://img.shields.io/badge/llms.txt-ready-0f172a"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/License-MIT-475569"></a>
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#migrating-from-cloud-vod--mps">Cloud Migration</a> ·
  <a href="#api-and-sdks">API &amp; SDKs</a> ·
  <a href="#deployment">Deployment</a> ·
  <a href="docs/README.md">Docs</a> ·
  <a href="docs/api/AGENT-GUIDE.md">Agent Guide</a> ·
  <a href="llms.txt">llms.txt</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

**OpenVaaS is a self-hosted video platform built with Go, FFmpeg, and OpenResty.** Run a complete video library on your own servers or private cloud. Upload a video once, transcode it into multiple resolutions, and deliver signed adaptive HLS streams to authorized viewers. If you already own a video library or object storage pipeline, deploy **OpenMPS** standalone to process existing files in S3-compatible buckets without re-uploading.

**One command starts all three services and the embedded web console.** In the all-in-one deployment, a Go process runs OpenVOD, OpenMPS, and the [Edge manager](docs/design/EDGE.md). The manager starts and supervises OpenResty, which handles playback requests. As traffic grows, [deploy each service separately](docs/ops/DEPLOY.md)—scaling FFmpeg workers for transcoding and Edge nodes for playback bandwidth.

| Goal | Start with | How it works |
|---|---|---|
| Manage a video library from upload to playback | [OpenVOD](docs/api/API-VOD.md) | Use the `VideoId` from an upload to manage categories and covers, track transcoding, and issue signed playback URLs. |
| Process existing files without re-uploading | [OpenMPS](docs/api/API-MPS.md) | Register an S3-compatible bucket (e.g., MinIO, Ceph, OSS, S3) and submit async jobs by bucket and object path for transcoding, snapshots, or watermarks. |
| Authorize playback and reduce origin load | [Edge](docs/api/API-VOD.md#播放) | Pass the VOD playback URL directly to the player. Edge verifies the signature and caches HLS playlists and segments. |

[![OpenVOD video library with thumbnails, categories and processing status](docs/assets/vod-library.png)](docs/ops/CONSOLE.md#点播工作流)

## Quickstart

### Run with Docker Compose (recommended)

The image includes FFmpeg and OpenResty. With Docker and Compose installed, run the following commands.

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
docker compose -f deploy/quickstart.yaml up --build
```

This starts all services and the web console on loopback ports:
- **VOD console & API**: `http://127.0.0.1:8080/console/`
- **MPS console & API**: `http://127.0.0.1:8090/console/`
- **Edge playback**: `http://127.0.0.1:8082`

Open the VOD console, select **English** from the globe menu, and sign in with the local demo account. Upload an MP4 using the `standard` template group; once transcoding finishes, open **Videos** to play it. The MPS console shows progress and errors for every job.

Stop with `docker compose -f deploy/quickstart.yaml down` (data persists in the named volume).

> [!WARNING]
> The demo access key ID (`openvaas-demo`) and secret (`openvaas-demo-secret`) are public. Never expose the demo service to the public internet.

### Verify the full pipeline with the demo script

Don't have an MP4 handy? Run the [demo script](scripts/demo.sh) in a second terminal. Even with Compose, the script runs on the host, where `make demo` needs Make, Go 1.26+, FFmpeg, and Python 3.

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

It generates a 6-second clip, uploads it, waits for transcoding, and fetches the first HLS segment through Edge. Look for `cache HIT` on the second fetch and `unsigned HTTP 403` when the signature is stripped. The sample stays in the library under `OpenVaaS demo`.

<details>
<summary>Run from source (without Docker)</summary>

Install Go 1.26+, Make, FFmpeg 5+ (with `libx264` and `aac`), and ffprobe. For OpenResty, see the [build prerequisites](docs/ops/DEPLOY.md#本地联调). Compose and `make run` bind the same loopback ports (8080, 8090, 8082), so run one at a time.

```sh
make openresty   # once: builds OpenResty into ./bin/openresty (about 5 minutes)
make run
```

`make run` starts OpenResty automatically. SQLite databases and media files live under `./data`.

</details>

<details>
<summary>More console screenshots</summary>

[![Player and renditions](docs/assets/vod-playback.png)](docs/assets/vod-playback.png)

[VOD dashboard](docs/assets/vod-overview.png) · [MPS dashboard](docs/assets/mps-overview.png) · [Console guide](docs/ops/CONSOLE.md) (Chinese)

</details>

### Agents, start here

Paste this prompt into Cursor, Claude Code, Codex, or your preferred AI assistant:

```markdown
Read the OpenVaaS llms.txt and the integration guide linked from it.
In my language, explain when to use OpenVOD with a VideoId and when
to use OpenMPS directly with a bucket and object path. Then show me
how to run the local demo from upload to signed playback through Edge.

https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt
```

## Migrating from Cloud VOD / MPS

Self-hosting gives you control over where videos live, where transcoding runs, and who can watch them—in exchange for owning infrastructure, storage egress, and operations. OpenVaaS provides the [Edge node software](docs/design/EDGE.md). You bring the delivery network, domains, and TLS.

| Cloud concept (AWS / Alibaba Cloud / Tencent Cloud) | OpenVaaS equivalent |
|---|---|
| Video library / `MediaId` / `FileId` | `OpenVOD` / `VideoId` |
| Transcoding preset / template group | `TemplateGroupId` (e.g., `standard`) |
| Async media jobs (transcode, snapshot, watermark) | `OpenMPS` (`Submit*Job` by bucket & object path) |
| Job callbacks / EventBridge / MNS | Signed callbacks with retry + periodic status polling |
| Signed playback URL + CDN edge cache | `Edge` verifies signatures and caches HLS playlists and segments. |

Before migrating, compare your existing API calls, parameters, and callback payloads against the [action index](docs/api/API-ACTIONS.md) and service guides.

**Scope boundaries (non-goals):** Live streaming, commercial DRM (Widevine/FairPlay), content moderation, and billing are intentionally outside OpenVaaS's scope.

## API and SDKs

OpenVaaS isolates resources by account. Sign backend requests with an access key and secret. Because the signing key identifies the account, ordinary calls omit `TenantId` and `UserId`. Check end-user permissions on your backend before issuing short-lived upload or [playback credentials](docs/api/API-VOD.md#播放).

Official [server SDKs](docs/api/SDK.md) are generated for [Go](sdk/go), [Java](sdk/java), [Python](sdk/python), and [TypeScript](sdk/typescript).

After starting OpenVaaS locally, query the demo account and upload a video:

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret

./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

The [upload example](examples/vod/upload.py) prints the `VideoId`, waits for transcoding, and lists the resolution of each rendition. If polling times out, inspect progress with `ListTranscodeTask` using that `VideoId` before retrying upload. To ingest and probe without transcoding, omit `TemplateGroupId` when calling `CreateUploadVideo`.

### For AI Agents & Automation

- **Full context**: [llms.txt](llms.txt) ([raw](https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt)) and [Agent Integration Guide](docs/api/AGENT-GUIDE.md)
- **Repo conventions**: [AGENTS.md](AGENTS.md)
- **Service boundary rule**: Some actions share a name across services with different inputs. For example, `SubmitSnapshotJob` takes a `VideoId` in [VOD](docs/api/API-VOD.md#截图), whereas [MPS](docs/api/API-MPS.md#作业) requires a bucket, object path, and snapshot configuration.

The [action index](docs/api/API-ACTIONS.md) covers this checkout. Against a running instance, fetch live specs without credentials (change port to `8090` for MPS):

```sh
base=http://127.0.0.1:8080
specs=$(mktemp -d)
curl -fsS "$base/api/actions" -o "$specs/actions.json"
curl -fsS "$base/api/openapi.json" -o "$specs/service.openapi.json"
curl -fsS "$base/api/identity.openapi.json" -o "$specs/identity.openapi.json"
ls "$specs"
```

## Deployment

[![OpenVOD submits signed jobs to OpenMPS. FFmpeg workers read and write media storage. Edge fetches the resulting files and serves signed HLS to players.](docs/assets/openvaas-architecture.png)](docs/assets/openvaas-architecture.png)

OpenVOD submits asynchronous jobs through the signed OpenMPS API and verifies callback signatures. OpenMPS retries failed webhook deliveries, and OpenVOD periodically polls unfinished jobs. Each service owns its business tables. Job state lives in the database; the optional Redis queue carries only job IDs.

- **Scaling**: Add FFmpeg workers independently when transcoding queues build up. Scale Edge nodes by adding instances with a unique `node_id`—purges and usage accounting are tracked per node. Start with one VOD instance—console sessions are in memory, so configure session affinity and test concurrent background jobs before adding VOD replicas. See [Architecture](docs/design/ARCHITECTURE.md) and the [Deployment Guide](docs/ops/DEPLOY.md).
- **Security**: Supports [HLS AES-128 encryption](docs/api/API-VOD.md#转码) and signed playback URLs.
- **Cost & sizing**: Benchmark each rendition with representative source files, factoring in storage for originals and renditions, egress, and ops overhead. See the [Transcode Baseline](docs/ops/BENCHMARK.md) for single-slot test conditions and the [Edge Baseline](docs/ops/EDGE-BENCHMARK.md) for the playback data plane.
- **Production readiness**: Walk through the [Delivery Checklist](docs/ops/VOD-DELIVERY.md) (account isolation, key rotation, backup/restore, rollback) and [Operations Guide](docs/ops/OPERATIONS.md) before going live.

## Contributing

See [AGENTS.md](AGENTS.md) for build and test instructions. Public APIs are generated from Go types and registration metadata. After changing an API, run `make gen` and commit the updated contracts and SDKs together. Run `make console` if the console or an embedded contract changed.

When [reporting a bug](https://github.com/grootgordon/OpenVaaS/issues), include the version, steps to reproduce, and a sanitized `RequestId`. Never include access keys, upload credentials, signed URLs, or private media.

[MIT license](LICENSE) · [SDK packaging and licensing](docs/api/SDK.md#本地打包)
