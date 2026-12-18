FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO off: a fully static binary that runs without a C library in the final image
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /dash . \
    && mkdir /data

# distroless/static: no shell or package manager, but has CA certificates (for HTTPS) and tzdata
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /dash /dash
# a new named volume copies this directory's ownership, so the nonroot user can write to it
COPY --from=build --chown=nonroot:nonroot /data /data

ENV PORT=8080 \
    CACHE_PATH=/data/cache.json
EXPOSE 8080
ENTRYPOINT ["/dash"]
