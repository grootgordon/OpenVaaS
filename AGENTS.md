# OpenVaaS development rules

- Write agent instructions and Git commit messages in English.
- Keep MPS independently deployable. VOD uses the signed MPS OpenAPI for media processing, verifies callbacks, and reconciles job status. Never access another service's business tables.
- Authenticate public MPS and VOD calls with AK/SK. Derive account scope from the signing key. Never require ordinary callers to pass `TenantId` or `UserId`. Restrict delegation to authorized service and admin actions.
- Enforce account isolation and read-only permissions on the server. Never log secrets or persist them in browser storage.
- Define public actions with typed Go requests and responses. Keep existing API versions backward compatible. Run `make gen` to regenerate OpenAPI, snapshots, and Go, Java, Python, and TypeScript SDKs. Commit generated changes together. Never hand-edit generated files.
- Use the latest stable Ant Design for console UI. Reuse `web/console` components and run `make console` after UI or embedded contract changes.
- Keep MySQL and SQLite migrations aligned. Never use foreign keys, locking reads, named locks, triggers, stored procedures, or scheduled events. Enforce relationships in application code.
- Keep job state in the database. Queue only job IDs. Make retries and duplicate callbacks safe.
- Test changed behavior. Run `make test` and `make vet` before committing code, plus `make sdk-smoke` for SDK changes.
- The edge data plane is OpenResty (nginx + LuaJIT), supervised by the Go `openvaas-edge` process. Run `make openresty` once to build it into `./bin/openresty`; without it the edge does not start and the tests that need it skip. The Lua modules live in `internal/edge/openresty/lua`; the hot path functions are pinned by a frozen oracle in `internal/edge/openresty/t/oracle` and a random differential test (`t/diff_test.lua`), so change them only together with that test. The nginx template (`internal/edge/openresty/nginx.conf.tmpl`) is rendered by the manager; its golden file (`internal/edge/testdata/nginx.conf.golden`) is updated with `go test ./internal/edge -run TestRenderGolden -update`.
- Prefer native MinIO and MySQL binaries for local integration. Use containers for deployment and verify them separately.
- Follow [docs/README.md](docs/README.md). Update affected requirements, design, or guides with the code. Record significant decisions as ADRs and run `make docs-check`.

## Finding the right API

- Start with the [integration guide](docs/api/AGENT-GUIDE.md), [action index](docs/api/API-ACTIONS.md) and [machine-readable catalog](llms.txt). Use [OpenVOD](docs/api/API-VOD-REFERENCE.md) for managed video IDs and [OpenMPS](docs/api/API-MPS-REFERENCE.md) for existing objects in registered buckets.
- For a running service inspect `GET /api/actions`, `GET /api/openapi.json` and `GET /api/identity.openapi.json`. Use the deployed contract when it differs from the checkout. Keep signing keys on trusted servers.
- Start a local demo with `make run` (run `make openresty` first, the edge needs it). In another terminal, `make demo` exercises upload, processing, signed HLS delivery, cache reuse and denial of unsigned requests. It creates one sample video in the local account.
- The edge design, its request path and the nginx pitfalls it depends on are documented in [docs/design/EDGE.md](docs/design/EDGE.md); the decision is in [ADR 0037](docs/adr/0037-openresty-edge.md).
