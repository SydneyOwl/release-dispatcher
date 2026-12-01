FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-trixie AS go
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o /out/release-dispatcher ./cmd/release-dispatcher

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends aapt apksigner ca-certificates default-jre-headless \
    && rm -rf /var/lib/apt/lists/* \
    && install -d -m 0700 -o 10001 -g 10001 /data
COPY --from=go /out/release-dispatcher /usr/local/bin/release-dispatcher
COPY --from=web /src/dist /app/web
ENV UPDATE_LISTEN=0.0.0.0:8080 UPDATE_DATA_DIR=/data UPDATE_WEB_DIR=/app/web JAVA_TOOL_OPTIONS=-Xmx192m
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/release-dispatcher"]
