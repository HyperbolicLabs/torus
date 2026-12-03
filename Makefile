VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build build-server build-linux test lint

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus ./cmd/torus

build-server:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/torus-server ./cmd/torus-server

build-linux:
	for arch in amd64 arm64; do \
		GOOS=linux GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus_linux_$$arch ./cmd/torus; \
	done

test:
	go test ./...

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"
