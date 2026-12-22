# OpenVaaS - build, test and run targets.
#
#   make build     build every binary into ./bin
#   make test      run all tests (needs ffmpeg for the integration tests)
#   make run       start the whole platform in one process (quickstart)
#   make demo      run the end-to-end demo against a running platform

GO ?= go
BIN := bin
SERVICES := openvaas openmps openmps-worker openvod openvaas-edge ovaas

.PHONY: all build test test-unit vet fmt run demo clean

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

clean:
	rm -rf $(BIN)
