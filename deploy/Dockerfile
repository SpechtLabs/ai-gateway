# Builds both binaries into one small image. The local stack picks the binary
# with `entrypoint`.
FROM node:26.15.0-alpine AS web
WORKDIR /src/web
RUN npm install --global pnpm@12.29.0
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY api /src/api
COPY web ./
RUN pnpm run build

FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY api api
COPY cmd cmd
COPY internal internal
COPY pkg pkg
COPY web/*.go web/
COPY --from=web /src/web/out web/out
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" -o /out/ ./cmd/aigw ./cmd/aigw-mock

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /
ENTRYPOINT ["/aigw"]
