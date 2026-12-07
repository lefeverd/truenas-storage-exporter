# Pinned by tag + multi-arch index digest; bump by hand.
FROM docker.io/library/golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/truenas-storage-exporter ./cmd/truenas-storage-exporter

# alpine for busybox's nsenter (see internal/host): the host's tools are run in its mount namespace.
FROM docker.io/library/alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
LABEL org.opencontainers.image.source="https://github.com/lefeverd/truenas-storage-exporter" \
      org.opencontainers.image.description="Prometheus exporter for TrueNAS storage health" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/truenas-storage-exporter /usr/local/bin/truenas-storage-exporter
EXPOSE 9635
ENTRYPOINT ["/usr/local/bin/truenas-storage-exporter"]
