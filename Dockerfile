# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend-builder
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY frontend/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend-builder
WORKDIR /src/backend
ARG TARGETOS
ARG TARGETARCH
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/oci-sniper ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
    && mkdir -p /app /data/keys /data/logs

WORKDIR /app
COPY --from=backend-builder /out/oci-sniper /app/oci-sniper
COPY --from=frontend-builder /src/frontend/dist /app/dist

ENV DATA_DIR=/data \
    STATIC_DIR=/app/dist \
    LISTEN_ADDR=0.0.0.0:8080 \
    TZ=Asia/Shanghai

EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/app/oci-sniper"]
