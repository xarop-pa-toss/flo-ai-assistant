---
type: operations
title: Build, run, and operate
description: The local and Docker build paths, one-container Compose runtime behind the existing Caddy, CI gates, the scheduled OpenWiki update pull request, the 15-day retention sweep and -telemetry-report, and the Phase 16 live acceptance checklist.
tags: [operations, docker, caddy, ci, github-actions, openwiki, telemetry, retention, deployment, acceptance]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-164e2da859b5277df81c7d94
    resource: repo://.github/workflows/ci.yml
  - id: openwiki-source-6d4b4e707b8d60b6ccfa3425
    resource: repo://.github/workflows/openwiki-update.yml
  - id: openwiki-source-273266bbe8a17b686b95bc7c
    resource: repo://cmd/flo/main.go
  - id: openwiki-source-e201e686a785f09b6d899f0b
    resource: repo://compose.yaml
  - id: openwiki-source-bb1ebe868e35e9e500714501
    resource: repo://Dockerfile
  - id: openwiki-source-d61fb9a5a24e8bea35d5c6c3
    resource: repo://internal/store/sqlite.go
  - id: openwiki-source-d3028a926ed36b2418bd0b45
    resource: repo://internal/telemetry/report.go
  - id: openwiki-source-5b54a58d1b51cd490b0e7162
    resource: repo://package.json
  - id: openwiki-source-e34613b7394725b70872f758
    resource: repo://PROJECT-ROADMAP.md
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---

# Build, run, and operate

Flo ships as one Go binary in one container serving the Vite bundle from `/app/dist`
and SQLite from `/data`. The home's existing Caddy owns `*.home` ingress; Flo
never adds a second proxy.

## Local gates

The routine check set is `bun install`, `bun run lint` (TypeScript type-checking
only — there is no ESLint/Prettier config), `bun run build`, `go test ./...`,
`go vet ./...`, `gofmt -l ./cmd ./internal`, and `go build ./cmd/flo` with
`CGO_ENABLED=1` for `mattn/go-sqlite3` [repo://package.json#L6-L12,
repo://.github/workflows/ci.yml#L29-L50].

## CI

`.github/workflows/ci.yml` runs three jobs on every push to `main` and every pull
request with pinned action SHAs: frontend (Bun 1.2.23, frozen lockfile, lint,
build, upload `dist/`), backend (Go 1.24, `gcc`/`libc6-dev`, gofmt check, vet,
test, build), and image (Buildx build with `push: false`). The image job needs
both other jobs, so a broken frontend or test stops it
[repo://.github/workflows/ci.yml#L1-L63].

## Container and Compose

The `Dockerfile` is three stages: `oven/bun:1.2-alpine` builds `dist/` from a
frozen lockfile; `golang:1.24-bookworm` builds the CGO binary with `-trimpath`;
`debian:bookworm-slim` copies binary and bundle, creates an unprivileged `flo`
user, defaults `FLO_ADDR=:3000`, `FLO_DB_PATH=/data/flo.sqlite`,
`FLO_WEB_DIR=/app/dist`, declares `VOLUME ["/data"]`, and healthchecks with
`/app/flo -healthcheck` [repo://Dockerfile#L1-L40].

`compose.yaml` runs a single `flo` service, `env_file: .env`, `restart:
unless-stopped`, a 20 s stop grace period, the `flo-data:/data` volume, a
`FLO_BIND_IP:3000` port binding, and JSON log rotation capped at 10 MB × 3
[repo://compose.yaml#L20-L51]. `GEMINI_API_KEY` is mandatory; `FLO_DATA_KEY` must
be present or the app refuses to start, and losing it makes encrypted credentials
unreadable [repo://compose.yaml#L1-L8].

Because Caddy terminates HTTP on another LXC, set `FLO_TRUSTED_PROXIES` to the
address Caddy connects from; otherwise every request reports the proxy IP and
the per-IP PIN bucket counts the whole household together, and startup logs a
warning when `FLO_SECURE_COOKIES=true` with the value empty
[repo://compose.yaml#L1-L18].

## OpenWiki updates

`.github/workflows/openwiki-update.yml` runs daily at 08:00 UTC and by manual
dispatch. It checks out full history so `openwiki code --update` can diff against
the last documented commit, installs `openwiki@0.9.0` with Node 22, runs with
`continue-on-error: true`, removes transient `openwiki/.run.json`, opens a
`openwiki/update` pull request containing `openwiki/`, `AGENTS.md`, and the
workflow file, and only then fails the run if the update failed — a partial
update stays mergeable so the next run diffs from it
[repo://.github/workflows/openwiki-update.yml#L1-L76].

## Telemetry and retention

Usage events stay on box in SQLite. Recording runs on one background goroutine
and is best-effort: a full queue drops events rather than delaying a reply
[repo://cmd/flo/main.go#L235-L250]. The retention sweep deletes conversation,
message, tool-audit, and usage rows before the calendar-anchored 15-day cutoff;
it is started only when `FLO_RETENTION_INTERVAL` is positive (`0` disables it,
a negative or unparseable value fails startup)
[repo://internal/store/sqlite.go#L630-L640,
repo://cmd/flo/main.go#L483-L500]. `-telemetry-report N` prints the same table as
`GET /api/telemetry/summary?days=N` from an offline copy of the database
[repo://cmd/flo/main.go#L72-L80,
repo://internal/telemetry/report.go#L12-L20].

## Phase 16 live acceptance

The code gates are green; the live exit gate is still open (deferred to
2026-12-12). The operator runs, in order: fix Soulbeet's `SECRET_KEY` and default
`admin` password until `curl -i https://music.home/mcp` stops returning
`503 mcp_unavailable`; set `FLO_SOULBEET_MCP_URL`, `FLO_NAVIDROME_USER`, and
`FLO_NAVIDROME_PASSWORD` and restart the container; connect from the owner
settings drawer (`[ música ]` → ligar, consent on music.home, card reads
`ligado`); then on the Surface exercise search, remote playback with seeking, a
guest session with no `soulbeet.*` tool, `/live` declaring only reads, and a
stopped Soulbeet producing a readable error. No token may appear in a log, a
`ToolResult`, or `/api/mcp/status`
[repo://PROJECT-ROADMAP.md#L115-L137].

## Related pages

- [Configuration and environment](../configuration/environment.md)
- [Music library and playback](../backend/music.md)
