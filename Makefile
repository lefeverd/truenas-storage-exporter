APP_NAME := truenas-storage-exporter
VERSION := $(shell git describe --tags --always --dirty)
BUILD_DIR := build
IMAGE := ghcr.io/lefeverd/$(APP_NAME)

.PHONY: build
build:
	mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o $(BUILD_DIR)/$(APP_NAME) -ldflags "-s -w -X main.version=$(VERSION)" ./cmd/$(APP_NAME)

.PHONY: test
test:
	go test ./...

.PHONY: lint
lint:
	go vet ./...
	golangci-lint run

.PHONY: image
image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .

.PHONY: clean
clean:
	rm -rf $(BUILD_DIR)

# Bumps the minor version and pushes the tag, which triggers the release workflow.
.PHONY: release
release:
	./release.sh minor
