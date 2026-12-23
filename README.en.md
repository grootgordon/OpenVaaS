<p align="center">
  <img src="web/console/static/openvaas.svg" width="72" alt="OpenVaaS">
</p>

<h1 align="center">OpenVaaS</h1>
<p align="center">
  <strong>Self-hosted video on demand, media processing and signed HLS delivery.</strong><br>
  Go · FFmpeg · S3-compatible storage · MIT
</p>
<p align="center">
  <a href="README.md">简体中文</a> · English · <a href="#quickstart">Quickstart</a> · <a href="docs/api/AGENT-GUIDE.md">Agent Guide</a> · <a href="docs/README.md">Documentation</a>
</p>

Upload an MP4, track it by `VideoId`, and play it back at multiple resolutions. OpenVaaS includes a video library, a processing service that can run on its own, and an edge cache that checks signatures on playlists and segments.

If you are evaluating a self-hosted alternative to Alibaba Cloud VOD, Tencent Cloud VOD or Baidu AI Cloud video services, start with the local demo. Your application controls viewer access. Media stays in your storage, and FFmpeg runs on your machines. Plan for API, authentication and delivery changes when migrating.

[![OpenVOD dashboard with recent uploads, processing status, storage and quotas](docs/assets/vod-overview.png)](docs/ops/CONSOLE.md)

## Quickstart

Install Go 1.26+, Make and FFmpeg 5+ with `ffprobe`, `libx264` and AAC. The binary embeds the console and uses SQLite and local files by default.

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

1. Open the [VOD console](http://127.0.0.1:8080/console/). Use `openvaas-demo` and `openvaas-demo-secret` on the local demo only.
2. Select **上传视频** (Upload video), choose a file and the `standard` template group. Select **开始上传** (Start upload).
3. Open **视频管理** (Video library) and select your video. After transcoding, preview adaptive HLS or switch between HD, SD and LD. Inspect the processing jobs in the [MPS console](http://127.0.0.1:8090/console/).

With Python 3 installed, run `make demo` in another terminal to generate a six-second clip. The command checks the master playlist, a variant, a segment, an edge cache hit and HTTP 403 responses for unsigned requests. It leaves the clip in your library.

For a single local container, run `docker compose -f deploy/quickstart.yaml up --build`. The demo publishes ports 8080, 8090 and 8082 on loopback. The console and most operations guides are currently in Chinese.

> [!IMPORTANT]
> Demo credentials are public. Before accepting real traffic, provision separate accounts and secrets, configure HTTPS and DNS, restrict network access, and test restore and rollback. See the [delivery checklist](docs/ops/VOD-DELIVERY.md).

## Console

| Video library | Player, renditions and metadata |
|:---:|:---:|
| [![Filter videos by title, category and status](docs/assets/vod-library.png)](docs/assets/vod-library.png) | [![Preview adaptive playback and individual renditions](docs/assets/vod-playback.png)](docs/assets/vod-playback.png) |

- **OpenVOD** manages video, image and attachment uploads, resumable multipart transfers, URL imports, categories, cover images, transcode groups, domains, signed callbacks, delivery history, audit logs and usage.
- **OpenMPS** handles probes, multi-rendition HLS and MP4, watermarks, snapshots, sprites, HLS AES-128, job pipelines and workflows. Use the [MPS console](docs/assets/mps-overview.png) independently for files already in object storage.
- **OpenVaaS Edge** serves signed media, rewrites HLS playlists, handles byte ranges, caches origin responses and processes purge and prefetch requests.

## Integrate

Use a server-side SDK with an access key and secret. The signing key determines account scope. Ordinary requests need no tenant or user ID. Give browsers short-lived upload or playback credentials and keep signing secrets in your backend.

```sh
# Local demo only
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
./bin/ovaas ListVideos --PageSize 5
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

The [Python example](examples/vod/upload.py) selects the account's default template group, streams the upload, waits for processing and lists playable renditions. Set `OPENVAAS_VOD_ENDPOINT` and `OPENVAAS_MPS_ENDPOINT` for other deployments.

| API | Contract | Server SDKs |
|---|---|---|
| Video on demand · 65 actions | [OpenAPI](docs/openapi/vod.openapi.json) · [Reference](docs/api/API-VOD-REFERENCE.md) | [Go](sdk/go) · [Java](sdk/java) · [Python](sdk/python) · [TypeScript](sdk/typescript) |
| Media processing · 52 public actions | [OpenAPI](docs/openapi/mps.openapi.json) · [Reference](docs/api/API-MPS-REFERENCE.md) | All four languages |
| Self-service access keys | [OpenAPI](docs/openapi/identity.openapi.json) · [Reference](docs/api/API-Identity-REFERENCE.md) | All four languages |
| Administrator accounts and keys | [OpenAPI](docs/openapi/admin.openapi.json) · [Reference](docs/api/API-Admin-REFERENCE.md) | All four languages |

Build local distributions with `make sdk-build`. The command checks the Go module archive, Java JAR, Python wheel and compiled npm package in a clean consumer directory and writes them to `bin/sdk/`.

**For coding agents** start with [llms.txt](llms.txt) and the [Agent Guide](docs/api/AGENT-GUIDE.md). Inspect the target service before choosing an action.

```sh
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/api/actions
curl -fsS http://127.0.0.1:8080/api/openapi.json -o /tmp/openvaas-vod.openapi.json
```

Business actions take V1-signed URL-encoded forms at `POST /` or `POST /{Action}`. Both use `/` as the canonical path for signing and require the signed `Action` field. See the [SDK guide](docs/api/SDK.md).

## Deployment and development

Deploy the VOD API, MPS control plane, workers and edge separately. VOD communicates with MPS via signed API calls, verifies callbacks and reconciles unfinished jobs. The database owns job state. Optional Redis queues carry only job IDs. See the [architecture](docs/design/ARCHITECTURE.md), [deployment guide](docs/ops/DEPLOY.md) and [S3 compatibility notes](docs/ops/S3-COMPAT.md).

OpenVaaS provides a deployable edge server. Operators provide the distribution network, TLS and capacity planning. Live streaming, commercial DRM, moderation and billing are outside the current feature set.

Read [AGENTS.md](AGENTS.md) before contributing. Run `make gen` after contract changes, `make console` after console or embedded contract changes, and `make test`, `make vet` and `make docs-check` before committing. Use `make sdk-smoke` for SDK changes. Include sanitized request IDs when [reporting issues](https://github.com/grootgordon/OpenVaaS/issues).

[Project license (MIT)](LICENSE) · [SDK packaging and licensing](docs/api/SDK.md#本地打包)
