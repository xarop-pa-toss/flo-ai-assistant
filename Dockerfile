# DRAFT — show to operator before commit.
# Frontend build only; no Node runtime in the final image.

FROM oven/bun:1.2-alpine AS frontend
WORKDIR /src
COPY package.json bun.lock ./
RUN bun install --frozen-lockfile
COPY . .
RUN bun run build

# CGO is required by mattn/go-sqlite3.
FROM golang:1.24-bookworm AS backend
WORKDIR /src
RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath -o /out/flo ./cmd/flo

FROM debian:bookworm-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
RUN groupadd --system flo \
    && useradd --system --gid flo --home-dir /app flo \
    && mkdir -p /app /data \
    && chown -R flo:flo /app /data

COPY --from=backend /out/flo /app/flo
COPY --from=frontend /src/dist /app/dist

USER flo
ENV FLO_ADDR=:3000 \
    FLO_DB_PATH=/data/flo.sqlite \
    FLO_WEB_DIR=/app/dist
VOLUME ["/data"]
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD ["/app/flo", "-healthcheck"]
CMD ["/app/flo"]
