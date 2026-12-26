# Builds every OpenVaaS binary in one stage and ships them in an OpenResty
# runtime image: the edge data plane runs as an OpenResty child process, so
# the image carries it and the host needs no extra dependency. FFmpeg is
# included because the MPS worker needs it; the VOD service does not use it.
#
#   docker build -f deploy/Dockerfile -t openvaas:latest .

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM openresty/openresty:1.31.9.1-alpine
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
 && adduser -D -u 10001 -h /var/lib/openvaas openvaas \
 && mkdir -p /var/lib/openvaas/identity /etc/openvaas \
 && chown -R openvaas:openvaas /var/lib/openvaas
COPY --from=build /out/ /usr/local/bin/

USER openvaas
WORKDIR /var/lib/openvaas
EXPOSE 8080 8082 8090
# Each compose service overrides the command (openmps, openvod, ...).
CMD ["openvaas", "serve", "--data", "/var/lib/openvaas", "--vod-listen", ":8080", "--mps-listen", ":8090", "--edge-listen", ":8082"]
