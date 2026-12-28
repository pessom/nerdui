# syntax=docker/dockerfile:1
# Multi-stage build for local/dev images (`make image`).
# Release images are built by GoReleaser from Dockerfile.goreleaser using prebuilt binaries.

FROM --platform=$BUILDPLATFORM node:26.15-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY api/ /src/api/
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w \
      -X github.com/pessom/nerdui/internal/version.Version=${VERSION} \
      -X github.com/pessom/nerdui/internal/version.Commit=${COMMIT} \
      -X github.com/pessom/nerdui/internal/version.Date=${DATE}" \
    -o /out/nerdui ./cmd/nerdui

# Host programs nerdctl runs and sh are links to nerdui (#145, ADR-0084): nerdui runs the
# host's program (hostroot.Programs: healthcheck timers, builds, port forwarding, AppArmor,
# journald), and sh runs the plain commands of healthchecks (`sh -c "nerdui healthcheck"`).
# distroless has no shell to make the links.
FROM --platform=$BUILDPLATFORM busybox:1.37 AS links
RUN mkdir -p /links/sbin /links/bin && \
    for p in systemd-run systemctl journalctl buildctl \
        iptables iptables-save iptables-restore ip6tables ip6tables-save ip6tables-restore \
        apparmor_parser; do ln -s /usr/local/bin/nerdui /links/sbin/$p; done && \
    ln -s /usr/local/bin/nerdui /links/bin/sh

# nerdui needs root to access the containerd socket and nerdctl state on the host,
# so the non-root distroless variant is intentionally not used.
FROM gcr.io/distroless/static-debian13
LABEL org.opencontainers.image.licenses="AGPL-3.0-only"
COPY LICENSE NOTICE /usr/share/doc/nerdui/
COPY --from=build /out/nerdui /usr/local/bin/nerdui
COPY --from=links /links/sbin/ /usr/local/sbin/
# /bin is a link to usr/bin
COPY --from=links /links/bin/ /usr/bin/
# nerdui manages the host from its container (--pid=host): the host's root filesystem is at
# /proc/1/root, and host programs (shell, scripts, the links above) run chrooted there.
ENV NERDUI_HOST_ROOT=/proc/1/root
EXPOSE 9443
ENTRYPOINT ["/usr/local/bin/nerdui"]
