# pcserver image, built by GitHub Actions (.github/workflows/server-image.yml)
# and run by Dokploy behind Traefik, which terminates HTTPS.
#
#   Internal HTTP port : 8080  (set the Dokploy domain's container port to 8080)
#   Data volume        : /data (SQLite database and backups/)
#   Default mode       : PCS_TLS_MODE=proxy
#
# The build context is the server/ folder.

# The compiler always runs natively; Go cross-compiles for the target platform.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
# modernc sqlite is pure Go, so no C toolchain is needed.
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/pcserver ./cmd/pcserver

FROM alpine:3.22
# tzdata: PCS_TZ=Asia/Jakarta needs the zone database. ca-certificates: outbound TLS.
# The shell stays, so `pcserver pair` and friends work from Dokploy's container terminal.
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 pcserver \
 && adduser -S -u 10001 -G pcserver -h /data -s /bin/sh pcserver \
 && mkdir -p /data/backups \
 && chown -R pcserver:pcserver /data \
 && chmod 0700 /data /data/backups
COPY --from=build /out/pcserver /usr/local/bin/pcserver

ENV PCS_TLS_MODE=proxy \
    PCS_HTTPS_ADDR=:8080 \
    PCS_DATA_DIR=/data

USER pcserver
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

CMD ["pcserver", "serve"]
