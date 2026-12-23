<p align="center">
  <img src="web/console/static/openvaas.svg" width="72" alt="">
</p>

<h1 align="center">OpenVaaS</h1>

<p align="center">
  <strong>An open-source alternative to cloud video on demand (VOD) and media processing services (MPS)</strong><br>
  Self-hosted deployment · FFmpeg transcoding · Signed HLS playback
</p>

<p align="center">
  <a href="go.mod"><img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-008eac?logo=go&amp;logoColor=white"></a>
  <a href="docs/api/API-MPS.md"><img alt="FFmpeg 5+" src="https://img.shields.io/badge/FFmpeg-5%2B-168246?logo=ffmpeg&amp;logoColor=white"></a>
  <a href="web/console/package.json"><img alt="React 19" src="https://img.shields.io/badge/React-19-087ea4?logo=react&amp;logoColor=61dafb"></a>
  <a href="docs/ops/CONSOLE.md#前端开发"><img alt="Ant Design 6" src="https://img.shields.io/badge/Ant%20Design-6-1677ff?logo=antdesign&amp;logoColor=white"></a>
  <a href="docs/openapi/vod.openapi.json"><img alt="OpenAPI 3.0.3" src="https://img.shields.io/badge/OpenAPI-3.0.3-54842f?logo=openapiinitiative&amp;logoColor=white"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/License-MIT-475569"></a>
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#api-and-sdks">API and SDKs</a> ·
  <a href="#deployment">Deployment</a> ·
  <a href="docs/README.md">Docs</a> ·
  <a href="docs/api/AGENT-GUIDE.md">Agent guide</a> ·
  <a href="llms.txt">llms.txt</a> ·
  <a href="README.md">中文</a>
</p>

**OpenVaaS is a self-hosted video platform built with Go and FFmpeg.** Run a video library on your own servers or in a private cloud. Upload a video once, transcode it into multiple resolutions and give authorized viewers an HLS stream that adapts to their connection. If you already have a video library, you can deploy OpenMPS on its own to process files in object storage.

With FFmpeg and ffprobe installed, **one binary runs all three services and the web console**. You can [deploy the services separately](docs/ops/DEPLOY.md) as demand grows, adding workers for transcoding and Edge nodes for playback traffic.

| Goal | Start with | How it works |
|---|---|---|
| Manage a video library from upload to playback | [OpenVOD](docs/api/API-VOD.md) | Use the `VideoId` from an upload to manage categories and covers, track transcoding and get signed playback URLs. |
| Process existing files without uploading them again | [OpenMPS](docs/api/API-MPS.md) | Register an S3-compatible bucket. Submit asynchronous jobs by bucket and object path to transcode videos, extract frames or add watermarks. |
| Authorize playback and reduce origin traffic | [Edge](docs/api/API-VOD.md#播放) | Give the player the URL returned by VOD. Edge verifies the signature and caches HLS playlists and segments. |

**Moving from a cloud provider?** You control where videos are stored and processed and who can watch them. You also take on infrastructure and operating costs. OpenVaaS includes Edge software. You provide the delivery network, domains and TLS. Before migrating, compare your API calls, parameters and callback formats with the [action index](docs/api/API-ACTIONS.md) and service guides.

[![OpenVOD video library with thumbnails, categories and processing status](docs/assets/vod-library.png)](docs/ops/CONSOLE.md#点播工作流)

## Quickstart

### Agents, start here

Copy this prompt into your AI assistant for a walkthrough of OpenVaaS from upload to playback.

```markdown
Read the OpenVaaS llms.txt and the integration guide linked from it.
In my language, explain when to use OpenVOD with a VideoId and when
to use OpenMPS directly with a bucket and object path. Then show me
how to run the local demo from upload to signed playback through Edge.

https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt
```

### Run locally

You'll need Go 1.26+, Make, FFmpeg 5+ and ffprobe. Check that your FFmpeg build includes the `libx264` and `aac` encoders.

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

This starts VOD, MPS and Edge in one process. The binary includes the console. SQLite databases and media files live under `./data`.

Open the [VOD console](http://127.0.0.1:8080/console/), select **English** from the globe menu and sign in with the demo account. Upload an MP4 with the `standard` template group. Once transcoding finishes, open **Videos** to play it. The [MPS console](http://127.0.0.1:8090/console/) shows progress and errors for each job.

> [!WARNING]
> The demo access key ID (`openvaas-demo`) and secret (`openvaas-demo-secret`) are public. Keep the demo off the public internet.

If you don't have an MP4 handy, run the [demo script](scripts/demo.sh) from the repository root in another terminal. It requires Python 3.

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

The script generates a six-second clip, uploads it and fetches the first HLS segment through Edge after transcoding. Look for `cache HIT` on the second fetch and `unsigned HTTP 403` when the script removes the signature. The clip stays in the library under `OpenVaaS demo`.

<details>
<summary>Run with Docker Compose</summary>

Run this from the repository root. Compose and `make run` bind the same loopback ports (8080, 8090 and 8082), so use one at a time.

```sh
docker compose -f deploy/quickstart.yaml up --build
```

Stop the service with `docker compose -f deploy/quickstart.yaml down`. The named volume retains your data.

</details>

<details>
<summary>Console screenshots</summary>

[![Player and renditions](docs/assets/vod-playback.png)](docs/assets/vod-playback.png)

[VOD dashboard](docs/assets/vod-overview.png) · [MPS dashboard](docs/assets/mps-overview.png) · [Console guide](docs/ops/CONSOLE.md) (Chinese)

</details>

## API and SDKs

OpenVaaS isolates resources by account. Sign requests on your backend with an access key and secret. The signing key identifies the account, so ordinary calls omit `TenantId` and `UserId`. Check user permissions before issuing short-lived upload or [playback credentials](docs/api/API-VOD.md#播放).

The [server SDKs](docs/api/SDK.md) are available in [Go](sdk/go), [Java](sdk/java), [Python](sdk/python) and [TypeScript](sdk/typescript). Once the local server is up, run these commands from the repository root to query the demo account and upload your own `movie.mp4`.

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

The [upload example](examples/vod/upload.py) prints the `VideoId`, waits for the transcode and lists the resolution of each rendition. If it times out, check `ListTranscodeTask` with that `VideoId` before uploading again. To upload and probe a file without transcoding, omit `TemplateGroupId` when calling `CreateUploadVideo`.

### For agents

The [integration guide](docs/api/AGENT-GUIDE.md) covers service selection, permissions and retries. [llms.txt](llms.txt) ([raw](https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt)) links to the API contracts and examples. For repository changes, see [AGENTS.md](AGENTS.md).

Some actions share a name across services but take different inputs. For instance, `SubmitSnapshotJob` takes a `VideoId` in [VOD](docs/api/API-VOD.md#截图) and a bucket, object path and snapshot configuration in [MPS](docs/api/API-MPS.md#作业).

The [action index](docs/api/API-ACTIONS.md) covers this checkout. For a running service, use the catalog and schemas it serves. These commands download the files to a temporary directory without credentials. Change the port to `8090` for MPS.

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

OpenVOD submits asynchronous jobs through the signed OpenMPS API and verifies callbacks. OpenMPS retries failed notifications, and OpenVOD periodically checks the status of unfinished jobs. Each service owns its business tables. The database stores job state. The optional Redis queue carries only job IDs.

If jobs start backing up, you can add FFmpeg workers independently. Start with one VOD instance. Console sessions live in memory, so configure session affinity and test concurrent background jobs before adding VOD replicas. See the [architecture](docs/design/ARCHITECTURE.md) and [deployment guide](docs/ops/DEPLOY.md).

OpenVaaS supports [HLS AES-128 encryption](docs/api/API-VOD.md#转码) and signed playback URLs. Live streaming, commercial DRM, moderation and billing are outside the project's scope.

- For cost estimates, time each rendition with representative source files. Include storage for originals and renditions, egress and staff time. The [benchmark](docs/ops/BENCHMARK.md) measures one worker slot at a time.
- Before going live, use the [deployment checklist](docs/ops/VOD-DELIVERY.md) to test account isolation, key rotation, restore and rollback. See the [operations guide](docs/ops/OPERATIONS.md) for troubleshooting.

## Contributing

See [AGENTS.md](AGENTS.md) for build and test instructions. Public APIs are defined in Go. After changing one, run `make gen` and commit the generated contracts and SDKs together. Run `make console` if the console or an embedded contract changed.

When [reporting a bug](https://github.com/grootgordon/OpenVaaS/issues), include the version, steps to reproduce and a sanitized `RequestId`. Leave out keys, upload credentials, signed URLs and private media.

[MIT license](LICENSE) · [SDK packaging and licensing](docs/api/SDK.md#本地打包)
