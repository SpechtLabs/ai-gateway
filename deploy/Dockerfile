# Builds both binaries into one small image. The local stack picks the binary
# with `entrypoint`. The stage `gateway` is the image without the mock, for a
# registry: `mise run image:push`.
#
# The build stages run on the machine's own platform and cross-compile, so an
# image for another platform takes no emulation.
FROM --platform=$BUILDPLATFORM oven/bun:1.5.0-alpine AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock web/bunfig.toml ./
RUN --mount=type=cache,target=/root/.bun/install/cache bun install --frozen-lockfile
COPY api /src/api
COPY web ./
RUN bun run build

FROM --platform=$BUILDPLATFORM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY api api
COPY cmd cmd
COPY internal internal
COPY pkg pkg
COPY web/*.go web/
COPY --from=web /src/web/out web/out
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.Date=${DATE}" \
    -o /out/ ./cmd/aigw ./cmd/aigw-mock

# The mock signs a token for anyone, so it stays out of what is pushed.
FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=build /out/aigw /aigw
ENTRYPOINT ["/aigw"]

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /
ENTRYPOINT ["/aigw"]
