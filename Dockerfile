# syntax=docker/dockerfile:1.7
#
# Probatio production image.
#
#   docker build -t probatio .                     # slim: multi-arch, ~25 MB, simplified 3D view
#   docker build -t probatio:kicad --target kicad . # + KiCad 10 & 3D library: realistic 3D (amd64)
#
# Data lives in /data (SQLite database). Run as a non-root user, read-only root FS friendly.

ARG GO_VERSION=1.27
ARG NODE_VERSION=24
ARG KICAD_IMAGE=kicad/kicad:10.0-full

# ---------- web UI ----------
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---------- Go binaries (pure Go, CGO off, cross-compiled) ----------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS api
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/ ./
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/probatio-server ./cmd/server && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/probatio ./cmd/probatio && \
    mkdir -p /out/data

# ---------- Espressif's QEMU: runs uploaded ESP32 firmware ----------
FROM debian:12-slim AS qemu
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl xz-utils && \
    case "$TARGETARCH" in \
      amd64) arch=x86_64;  sum=071d117c44a6e9a1bc8664ab63b592d3e17ceb779119dcb46c59571a4a7a88c9 ;; \
      arm64) arch=aarch64; sum=43552f32b303a6820d0d9551903e54fc221aca98ccbd04e5cbccbca881548008 ;; \
      *) echo "no Espressif QEMU for $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    curl -fsSL -o /tmp/qemu.tar.xz "https://github.com/espressif/qemu/releases/download/esp-develop-9.0.0-20240606/qemu-xtensa-softmmu-esp_develop_9.0.0_20240606-${arch}-linux-gnu.tar.xz" && \
    echo "$sum  /tmp/qemu.tar.xz" | sha256sum -c - && \
    tar -xJf /tmp/qemu.tar.xz -C /opt

# ---------- kicad: official KiCad 10 image (kicad-cli + 3D model library) ----------
FROM ${KICAD_IMAGE} AS kicad
USER root
RUN apt-get update && apt-get install -y --no-install-recommends libsdl2-2.0-0 libslirp0 && \
    rm -rf /var/lib/apt/lists/* && mkdir -p /data /app && chown 65532:65532 /data
COPY --from=qemu /opt/qemu /opt/qemu
RUN /opt/qemu/bin/qemu-system-xtensa -machine help | grep -q '^esp32 '
COPY --from=api /out/probatio-server /out/probatio /app/
COPY --from=web /web/dist /app/web
ENV ADDR=:8080 \
    DB_PATH=/data/probatio.db \
    STATIC_DIR=/app/web \
    LOG_FORMAT=json \
    HOME=/tmp \
    KICAD_CLI=/usr/bin/kicad-cli \
    KICAD_3DMODEL_DIR=/usr/share/kicad/3dmodels \
    QEMU_XTENSA=/opt/qemu/bin/qemu-system-xtensa \
    PATH=/app:$PATH
# same user as the other targets, so they can share one data volume
USER 65532:65532
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["/app/probatio-server", "healthcheck"]
ENTRYPOINT ["/app/probatio-server"]

# ---------- firmware: slim + Espressif's QEMU, runs uploaded ESP32 firmware ----------
FROM debian:12-slim AS firmware
RUN apt-get update && apt-get install -y --no-install-recommends \
      libgcrypt20 libglib2.0-0 libpixman-1-0 libsdl2-2.0-0 libslirp0 && \
    rm -rf /var/lib/apt/lists/* && mkdir /data && chown 65532:65532 /data
COPY --from=qemu /opt/qemu /opt/qemu
RUN /opt/qemu/bin/qemu-system-xtensa -machine help | grep -q '^esp32 '
COPY --from=api /out/probatio-server /out/probatio /app/
COPY --from=web /web/dist /app/web
ENV ADDR=:8080 \
    DB_PATH=/data/probatio.db \
    STATIC_DIR=/app/web \
    LOG_FORMAT=json \
    QEMU_XTENSA=/opt/qemu/bin/qemu-system-xtensa \
    PATH=/app:$PATH
USER 65532:65532
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/app/probatio-server", "healthcheck"]
ENTRYPOINT ["/app/probatio-server"]

# ---------- slim (default): distroless, no shell, non-root ----------
FROM gcr.io/distroless/static-debian12:nonroot AS slim
COPY --from=api /out/probatio-server /out/probatio /app/
COPY --from=web /web/dist /app/web
COPY --from=api --chown=65532:65532 /out/data /data
ENV ADDR=:8080 \
    DB_PATH=/data/probatio.db \
    STATIC_DIR=/app/web \
    LOG_FORMAT=json \
    PATH=/app
USER 65532:65532
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/app/probatio-server", "healthcheck"]
ENTRYPOINT ["/app/probatio-server"]
