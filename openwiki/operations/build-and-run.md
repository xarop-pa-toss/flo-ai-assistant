---
type: operations-reference
title: Build and run
description: Bun scripts, dev versus production serving, lint limits, and the operator-owned deployment boundary for Flo AI Assistant.
tags: [operations, build, bun, vite, deployment-boundary]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-5b54a58d1b51cd490b0e7162
    resource: repo://package.json
  - id: openwiki-source-e34613b7394725b70872f758
    resource: repo://PROJECT-ROADMAP.md
  - id: openwiki-source-23775c3de52f3ab95a13cb8b
    resource: repo://README.md
  - id: openwiki-source-af559fee7f56cc7abf2bba79
    resource: repo://server.ts
  - id: openwiki-source-5e1b077422a94ae165e88e4e
    resource: repo://vite.config.ts
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Build and run

Requirements: Bun for package management/scripts, Node 20+ for the production server bundle, and a Gemini API key with access to the configured Live, text, and TTS models [repo://README.md#L15-L19].

## Scripts

| Script | Command | Effect |
|--------|---------|--------|
| `bun run dev` | `tsx server.ts` | Express with Vite middleware; HMR unless `DISABLE_HMR=true` |
| `bun run build` | `vite build && esbuild server.ts --bundle --platform=node --format=cjs --packages=external --sourcemap --outfile=dist/server.cjs` | Static assets plus bundled server |
| `bun run start` | `node dist/server.cjs` | Production serving of `dist/` |
| `bun run clean` | `rm -rf dist server.js` | Remove build output |
| `bun run lint` | `tsc --noEmit` | TypeScript type check only |

These commands are defined verbatim in `package.json` [repo://package.json#L6-L12]. `bun run lint` is **not** style linting: there is no ESLint or Prettier configuration, and AGENTS.md explicitly forbids claiming style enforcement [repo://AGENTS.md#L27-L33, repo://README.md#L41-L42].

## Development flow

```sh
bun install
cp .env.example .env   # set GEMINI_API_KEY for local use
bun run dev
```

The app listens on `http://localhost:3000`; in dev it installs Vite's SPA middleware (`createViteServer({ server: { middlewareMode: true }, appType: "spa" })`) instead of static files [repo://AGENTS.md#L37-L42, repo://server.ts#L273-L278]. `DISABLE_HMR=true` turns off HMR and file watching to reduce flicker/CPU during agent edits [repo://vite.config.ts#L13-L21].

## Production flow

`bun run build` produces Vite static output plus `dist/server.cjs`; `bun run start` runs that bundle with `NODE_ENV=production` [repo://README.md#L39-L40, repo://package.json#L8-L9]. The server then serves `dist/` with `express.static` and an SPA fallback to `dist/index.html` [repo://server.ts#L279-L285]. In AI Studio, secrets and `APP_URL` are injected automatically instead of a local `.env` [repo://AGENTS.md#L44-L45].

## Verification baseline and deployment boundary

There are no tests yet; Phase 1 of the roadmap requires `bun run lint` and `bun run build` to pass (or failures to be documented with exact output) before operability hardening [repo://PROJECT-ROADMAP.md#L9-L17, repo://PROJECT-ROADMAP.md#L24-L29].

This repository intentionally contains no Dockerfile, `.dockerignore`, compose file, CI workflow, Helm chart, Kubernetes manifest, or cloud deploy config. The operator owns that layer as a DevOps training exercise; agents must stop and ask before adding such files [repo://README.md#L66-L68, repo://PROJECT-ROADMAP.md#L17-L17, repo://PROJECT-ROADMAP.md#L50-L54, repo://PROJECT-ROADMAP.md#L84-L84].

## Related pages

- [Configuration and secrets](../configuration/environment.md)
- [Architecture overview](../architecture/overview.md)
