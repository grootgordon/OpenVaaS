# OpenVaaS - build, test and run targets.
#
#   make build     build every binary into ./bin
#   make openresty build OpenResty for the edge data plane into ./bin/openresty
#   make test      run tests (full integration coverage needs FFmpeg and OpenResty)
#   make run       start the platform with a supervised OpenResty child (quickstart)
#   make demo      run the end-to-end demo against a running platform

GO ?= go
BIN := bin
SERVICES := openvaas openmps openmps-worker openvod openvaas-edge ovaas

# Exported when the local OpenResty build exists: run and demo hand it to the
# edge manager, the integration tests find the data plane through it.
OPENRESTY_BIN := $(wildcard $(CURDIR)/bin/openresty/bin/openresty)
ifneq ($(OPENRESTY_BIN),)
export OPENVAAS_OPENRESTY = $(OPENRESTY_BIN)
export OPENVAAS_TEST_OPENRESTY = $(OPENRESTY_BIN)
endif

.PHONY: all build openresty test test-unit test-minio test-mysql test-redis test-containers vet fmt run demo clean gen docs-check sdk-smoke sdk-build bench bench-edge

all: build

build:
	@mkdir -p $(BIN)
	@for s in $(SERVICES); do \
		echo "building $$s"; \
		$(GO) build -o $(BIN)/$$s ./cmd/$$s || exit 1; \
	done

test:
	@if [ ! -x "$(OPENRESTY_BIN)" ]; then \
		echo "note: no local OpenResty build, the edge integration tests are skipped (run 'make openresty')."; \
	fi
	$(GO) test ./... -count=1

openresty:
	./scripts/build-openresty.sh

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
	@if [ ! -x "$(OPENRESTY_BIN)" ]; then \
		echo "note: the edge data plane needs OpenResty; run 'make openresty' (about 5 minutes) if the edge does not start."; \
	fi
	$(BIN)/openvaas serve --data ./data

demo: build
	@if [ ! -x "$(OPENRESTY_BIN)" ]; then \
		echo "note: the edge data plane needs OpenResty; run 'make openresty' (about 5 minutes) if the edge does not start."; \
	fi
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

# Edge data plane benchmark: runs both engines with the same inputs and
# prints a comparison table (docs/ops/EDGE-BENCHMARK.md). Pass BENCH_OUT=... to
# keep the raw JSON of every run.
bench-edge:
	./scripts/bench-edge.sh

clean:
	rm -rf $(BIN)

.PHONY: console
console:
	cd web/console && npm ci && npm run build
