# syntax=docker/dockerfile:1

# KubeBench image: the Go server with the built frontend embedded, on a
# distroless nonroot base. The build stages run on the build host
# ($BUILDPLATFORM) and cross-compile for $TARGETOS/$TARGETARCH, so a
# multi-arch build needs no emulation:
#
#   docker buildx build --platform linux/amd64,linux/arm64 \
#     --build-arg VERSION=0.8.2 --build-arg COMMIT="$(git rev-parse --short HEAD)" \
#     --build-arg DATE="$(git log -1 --format=%cI)" -t ghcr.io/shavell/kubebench:0.8.2 .
#
# `make image` does the same for the local platform.

# Toolchains: the image is built with the Go release of backend/go.mod's
# toolchain line and the Node major version that CI tests with. CI, the
# release workflow and `make image` pass both (GO_VERSION from
# scripts/go-toolchain.sh, NODE_MAJOR from the workflows' NODE_VERSION);
# a base image that does not match them fails the build. The defaults only
# serve a plain `docker build`.
ARG GO_VERSION=1.27.5
ARG NODE_MAJOR=24

# Base images are pinned by the digest of their multi-arch index (tag kept
# for readability); Dependabot's docker ecosystem bumps tag and digest
# together, so every build of a commit uses the same bytes.
FROM --platform=$BUILDPLATFORM node:24-trixie-slim@sha256:fc3d17e5f2086c620cceb5410af6a7b1e44e6e3079865fbd991101784c896fe6 AS node
ARG NODE_MAJOR
RUN node --version | grep -q "^v${NODE_MAJOR}\\." \
 || { echo "the node image runs $(node --version), not Node ${NODE_MAJOR}" >&2; exit 1; }

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS go
ARG GO_VERSION
# Never download another toolchain: the image's Go builds the server.
ENV GOTOOLCHAIN=local
RUN test "$(go env GOVERSION)" = "go${GO_VERSION}" \
 || { echo "the golang image has $(go env GOVERSION), not go${GO_VERSION}" >&2; exit 1; }

# 1. Frontend (Vite) -> /src/dist
FROM node AS frontend
WORKDIR /src
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-audit --no-fund
# CHANGELOG.md is bundled for What's new (src/core/updates/changelog.ts).
COPY index.html vite.config.ts tsconfig*.json CHANGELOG.md ./
COPY public/ public/
COPY src/ src/
RUN npm run build

# 2. Go server with the frontend embedded (go:embed of internal/web/dist).
# CGO stays off: SQLite is the pure-Go modernc driver.
FROM go AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY backend/ ./
COPY --from=frontend /src/dist/ internal/web/dist/
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
      -o /out/kubebench . \
 && mkdir -p -m 0775 /out/rootfs/data

# 3. Runtime: static binary only; no shell, no package manager.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
LABEL org.opencontainers.image.title="KubeBench" \
      org.opencontainers.image.licenses="GPL-3.0-only" \
      org.opencontainers.image.description="VSCode-style Kubernetes workbench: workloads, logs, shells, YAML, Helm and metrics for many clusters in one web UI" \
      org.opencontainers.image.url="https://github.com/Shavell/kubebench" \
      org.opencontainers.image.source="https://github.com/Shavell/kubebench" \
      org.opencontainers.image.documentation="https://github.com/Shavell/kubebench/blob/main/docs/deployment.md" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${DATE}"
COPY --from=backend /out/kubebench /kubebench
# GPL-3.0 §4: the image carries the license text.
COPY LICENSE /LICENSE
# An image-owned /data lets Docker seed named volumes with nonroot ownership.
# Group 0 with group write (0775) lets an arbitrary UID in group root write
# it too (OpenShift SCCs, `docker run --user <uid>:0`). It is copied as an
# entry of a tree because COPY creates a destination directory with mode 0755.
COPY --from=backend --chown=65532:0 /out/rootfs/ /
ENV PORT=9876 \
    KUBEBENCH_DATA_DIR=/data \
    KUBEBENCH_DB=/data/kubebench.db
EXPOSE 9876
VOLUME ["/data"]
USER 65532:65532
# distroless has no shell or curl: the binary probes its own /healthz.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/kubebench", "healthcheck"]
ENTRYPOINT ["/kubebench"]
