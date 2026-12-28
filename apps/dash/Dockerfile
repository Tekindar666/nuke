FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO off: a fully static binary that runs without a C library in the final image
# (modernc.org/sqlite is pure Go, so it needs none)
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /dash . \
    && mkdir /data /db

# distroless/static: no shell or package manager, but has CA certificates (for HTTPS) and tzdata
FROM gcr.io/distroless/static-debian12:nonroot
# the user the container runs as; compose sets it to Ed's host user (default: distroless nonroot)
ARG UID=65532
ARG GID=65532
COPY --from=build /dash /dash
# a new named volume copies these directories' ownership, so that user can write to them
COPY --from=build --chown=${UID}:${GID} /data /data
COPY --from=build --chown=${UID}:${GID} /db /db

# HOST_NET: the container's /proc/net shows only its own sockets, so host ports and
# Tailscale stay unavailable unless the host's tables are mounted there (see README).
ENV PORT=8080 \
    CACHE_PATH=/data/cache.json \
    DB_PATH=/db/backlogger.db \
    SCREENTIME_DB_PATH=/db/screentime.db \
    FEED_DB_PATH=/db/feed.db \
    MEMORY_DB_PATH=/db/memory.db \
    HOST_NET=/host/net
EXPOSE 8080
ENTRYPOINT ["/dash"]
