# syntax=docker/dockerfile:1
#
# A container image that carries Paca, its Linux guest assets, and the tools
# Paca shells out to. Paca is a hypervisor host, not a container runtime: the
# container still needs /dev/kvm from a Linux host, passed with
# `--device /dev/kvm`. See docs/docker.md for the runtime contract and the Vole
# runner example.
#
#   docker build -t paca .
#   docker buildx build --platform linux/amd64,linux/arm64 -t paca .
#
# Guest assets are built in the build stage from the pinned Alpine release and
# are not committed to the image source. Distributing the resulting image
# distributes the Alpine GPL-2.0 kernel; see docs/licensing.md.

ARG GO_IMAGE=golang:1.27.4-bookworm
ARG RUNTIME_IMAGE=debian:bookworm-slim
ARG PACA_ALPINE_IMAGE=alpine:3.22
ARG PACA_SCRATCH_SIZE=8G
ARG VERSION=dev

FROM --platform=${BUILDPLATFORM} ${GO_IMAGE} AS build

ARG TARGETARCH
ARG PACA_ALPINE_IMAGE
ARG PACA_SCRATCH_SIZE
ARG VERSION

# build-linux-guest.sh needs curl, tar, gzip, cpio, find, perl (for the arm64
# Image) and mkfs.ext4 for the scratch template. build-agents.sh needs the Go
# toolchain from the base image. The scratch template is not shipped in the
# final image: a sparse ext4 file stored in a layer is extracted as a full file,
# so packaging/docker-entrypoint.sh creates it in PACA_HOME at container start.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates cpio curl e2fsprogs findutils gzip perl tar \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY . .

# Windows checkouts can carry CRLF line endings; the POSIX host build scripts
# run under /bin/sh and must be LF.
RUN find scripts -name '*.sh' -exec sed -i 's/\r$//' {} +

RUN set -eu; \
    arch="${TARGETARCH:-}"; \
    case "$arch" in \
      amd64|arm64) ;; \
      *) arch="$(dpkg --print-architecture)" ;; \
    esac; \
    case "$arch" in \
      amd64|arm64) ;; \
      *) echo "paca: unsupported architecture $arch; only linux/amd64 and linux/arm64 are supported" >&2; exit 2 ;; \
    esac; \
    printf '%s\n' "$arch" > /tmp/targetarch; \
    PACA_ARCH="$arch" \
    PACA_ALPINE_IMAGE="$PACA_ALPINE_IMAGE" \
    PACA_SCRATCH_SIZE="$PACA_SCRATCH_SIZE" \
    PACA_LINUX_GUEST_DIR=/out/linux-guest \
      scripts/build-linux-guest.sh

RUN set -eu; \
    arch=$(cat /tmp/targetarch); \
    mkdir -p /out/assets/linux; \
    cp /out/linux-guest/vmlinuz /out/assets/linux/vmlinuz; \
    if [ -f /out/linux-guest/Image ]; then \
      cp /out/linux-guest/Image /out/assets/linux/Image; \
    fi; \
    if [ "$arch" = arm64 ]; then \
      ln -s Image /out/assets/linux/kernel; \
    else \
      ln -s vmlinuz /out/assets/linux/kernel; \
    fi; \
    cp /out/linux-guest/paca-initramfs.cpio.gz /out/assets/linux/initramfs.cpio.gz; \
    cp /out/linux-guest/paca-initramfs-net.cpio.gz /out/assets/linux/initramfs-net.cpio.gz

# Build the embedded guest agents, then cross-build the host binary for the
# target architecture. scripts/build-agents.sh builds a host for the build
# platform, so the target binary is built explicitly with the same tag.
RUN set -eu; \
    arch=$(cat /tmp/targetarch); \
    PACA_VERSION="$VERSION" scripts/build-agents.sh; \
    ldflags="-s -w -buildid="; \
    if [ -n "${VERSION:-}" ]; then \
      ldflags="$ldflags -X main.version=$VERSION"; \
    fi; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      go build -trimpath -tags paca_embedded_agents -ldflags "$ldflags" \
      -o /out/paca ./cmd/paca

FROM ${RUNTIME_IMAGE} AS paca

# Paca's Linux host shells out to cp and tar, uses git and ssh for remote image
# stores, and needs mkfs.ext4 to create the sparse scratch template once per
# PACA_HOME. Everything else is in the static paca binary.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates coreutils e2fsprogs git gzip openssh-client tar \
 && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/paca /usr/local/bin/paca
COPY --from=build /out/assets/linux /usr/share/paca/linux
COPY packaging/docker-entrypoint.sh /usr/local/bin/paca-entrypoint
COPY LICENSE NOTICE /usr/share/doc/paca/

RUN sed -i 's/\r$//' /usr/local/bin/paca-entrypoint \
 && chmod 0755 /usr/local/bin/paca /usr/local/bin/paca-entrypoint \
 && mkdir -p /var/lib/paca

# Guest assets live outside PACA_HOME so a volume mounted over PACA_HOME cannot
# hide them. PACA_HOME holds images, runs, the image store and the scratch
# template.
ENV PACA_HOME=/var/lib/paca \
    PACA_BIN=/usr/local/bin/paca \
    PACA_LINUX_KERNEL=/usr/share/paca/linux/kernel \
    PACA_LINUX_INITRAMFS=/usr/share/paca/linux/initramfs.cpio.gz \
    PACA_LINUX_INITRAMFS_NET=/usr/share/paca/linux/initramfs-net.cpio.gz

WORKDIR /var/lib/paca

ENTRYPOINT ["/usr/local/bin/paca-entrypoint"]
