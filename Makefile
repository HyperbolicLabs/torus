VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: help build build-linux test lint snapshot

help: ## Displays this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

build: ## Builds the local torus bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus ./cmd/torus

build-linux: ## Builds the torus bin for Linux GOOS
	for arch in amd64 arm64; do \
		GOOS=linux GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/torus_linux_$$arch ./cmd/torus; \
	done

test: ## Run go tests
	go test ./...

lint: ## Run go lints
	go vet ./...
	test -z "$$(gofmt -l .)"

snapshot: ## The release's CLI assets in dist/, unsigned and unpublished.
	go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --snapshot --clean --skip=sign
