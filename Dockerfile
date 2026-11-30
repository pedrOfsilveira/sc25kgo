# syntax=docker/dockerfile:1
#
# Two-stage build: compile a static binary (no CGO thanks to modernc.org/sqlite),
# then copy it into a tiny distroless image (~10 MB total).
#
# The container runs as root on purpose: Fly.io volumes are mounted owned by
# root, so a non-root user could not create the database. On Fly each app runs
# in its own micro-VM; on a VPS prefer the systemd unit in deploy/.
#
#   docker build -t sc25k .
#   docker run -p 8080:8080 -v sc25k-data:/data sc25k

# The build stage always runs on the host architecture and cross-compiles,
# so multi-arch images (docker buildx --platform linux/amd64,linux/arm64)
# don't need slow emulation.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/sc25k .

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/sc25k /sc25k

ENV SC25K_DB=/data/sc25k.db \
    SC25K_LOG_FORMAT=json
VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/sc25k"]
