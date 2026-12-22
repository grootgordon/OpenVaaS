# Builds every OpenVOD binary in one stage and ships them in a small runtime
# image. The image contains FFmpeg because the MPS worker needs it; the VOD
# and edge services do not use it.
#
#   docker build -f deploy/Dockerfile -t openvod:latest .

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3.22
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
 && adduser -D -u 10001 -h /var/lib/openvod openvod \
 && mkdir -p /var/lib/openvod /etc/openvod \
 && chown -R openvod:openvod /var/lib/openvod
COPY --from=build /out/ /usr/local/bin/

USER openvod
WORKDIR /var/lib/openvod
EXPOSE 8080 8082 8090
# Each compose service overrides the command (openvod-mps, openvod-vod, ...).
CMD ["openvod", "serve", "--data", "/var/lib/openvod"]
