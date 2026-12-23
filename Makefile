# OpenVaaS - build, test and run targets.
#
#   make build     build every binary into ./bin
#   make test      run all tests (needs ffmpeg for the integration tests)
#   make run       start the whole platform in one process (quickstart)
#   make demo      run the end-to-end demo against a running platform

GO ?= go
BIN := bin
SERVICES := openvaas openmps openmps-worker openvod openvaas-edge ovaas

.PHONY: all build test test-unit test-minio test-mysql test-redis test-containers vet fmt run demo clean gen docs-check sdk-smoke sdk-build bench

all: build

build:
	@mkdir -p $(BIN)
	@for s in $(SERVICES); do \
		echo "building $$s"; \
		$(GO) build -o $(BIN)/$$s ./cmd/$$s || exit 1; \
	done

test:
	$(GO) test ./... -count=1

test-minio:
	./scripts/test-minio.sh ./...

test-mysql:
	./scripts/test-mysql.sh ./...

test-redis:
	./scripts/test-redis.sh ./...

# Run against an isolated Compose project on a deployment host.
test-containers:
	python3 scripts/verify-containers.py

test-unit:
	$(GO) test ./pkg/... -count=1

vet:
	$(GO) vet ./...

fmt:
	gofmt -w cmd internal pkg

run: build
	$(BIN)/openvaas serve --data ./data

demo: build
	./scripts/demo.sh

# Regenerate every contract artifact: snapshot, OpenAPI, reference, SDKs.
gen:
	$(GO) run ./cmd/openvaas-apidoc -write

# Check links, ADRs, API references, snapshots and generated clients without rewriting them.
docs-check:
	$(GO) test -count=1 ./cmd/openvaas-apidoc ./internal/mps ./internal/vod ./pkg/identity \
		-run '^Test(Docs.*|ContractSnapshot|GeneratedArtifacts|VODPublicContract|IdentityArtifacts)$$'

# Produce installable client archives without publishing them.
sdk-build:
	./scripts/sdk-build.sh

# Drive a local all-in-one with every available SDK: submit, query, callback.
sdk-smoke:
	./scripts/sdk-smoke.sh

# Performance baseline (D4): writes docs/ops/BENCHMARK.md. Software and hardware
# encoders are reported separately; pass ENCODERS=... to choose them.
ENCODERS ?= libx264
bench:
	$(GO) run ./cmd/openvaas-bench -encoders $(ENCODERS) -out docs/ops/BENCHMARK.md

clean:
	rm -rf $(BIN)

.PHONY: console
console:
	cd web/console && npm ci && npm run build
