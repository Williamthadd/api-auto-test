# API, worker, migrate and admin binaries plus k6. One image serves all of them.
# Build context: the repository root (see compose.yaml).
FROM golang:1.27-alpine AS build
ENV CGO_ENABLED=0

# k6 is AGPL-3.0: built unmodified from upstream source (docs/licenses.md).
# Keep the version equal to K6_VERSION in the Makefile.
RUN GOBIN=/out go install -trimpath -ldflags="-s -w" go.k6.io/k6@v1.8.2

WORKDIR /src/apps/api
COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api ./
ARG VERSION=docker
RUN go build -trimpath \
    -ldflags="-s -w -X github.com/williamthadd/api-auto-test/apps/api/internal/version.Version=${VERSION}" \
    -o /out/ ./cmd/...

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 aat \
 && install -d -o aat -g aat -m 0700 /var/lib/aat
COPY --from=build /out/ /usr/local/bin/
COPY k6/engine /app/k6/engine
COPY --chmod=0755 deploy/docker/entrypoint.sh /usr/local/bin/entrypoint.sh
WORKDIR /app
USER aat
ENTRYPOINT ["entrypoint.sh"]
