VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build build-linux test lint snapshot

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus ./cmd/torus

build-linux:
	for arch in amd64 arm64; do \
		GOOS=linux GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus_linux_$$arch ./cmd/torus; \
	done

test:
	go test ./...

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"

# The release's CLI assets in dist/, unsigned and unpublished.
snapshot:
	go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --snapshot --clean --skip=sign
