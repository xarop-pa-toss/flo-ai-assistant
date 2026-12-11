---
type: "Reference"
title: "Admin console"
openwiki_generated: true
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-a496f07c52d5f9f837d1e79e
    resource: repo://docs/design/admin-console.md
  - id: openwiki-source-2c7759e2a2d503a4a8967ffd
    resource: repo://internal/admin/audit.go
  - id: openwiki-source-8bfd0d009bc6d0f01c1f78b3
    resource: repo://internal/auth/session.go
  - id: openwiki-source-8239ac5df0173270388a1891
    resource: repo://internal/config/policy.go
  - id: openwiki-source-38a310ce1a0997713e61d5e6
    resource: repo://internal/httpapi/admin.go
  - id: openwiki-source-f0d5fbdb35e4602ac2842bf9
    resource: repo://internal/httpapi/routes.go
  - id: openwiki-source-55cfee7ea368b05d4da19ffc
    resource: repo://internal/store/admin_migration_test.go
  - id: openwiki-source-d61fb9a5a24e8bea35d5c6c3
    resource: repo://internal/store/sqlite.go
  - id: openwiki-source-4a81fcd95533ed8ba5a77739
    resource: repo://internal/store/store.go
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---


# Admin console

The admin console is the household's operator surface. It is deliberately
separate from "owner": a member may run Flo and link the music server without
being able to read the effective configuration, change a security-relevant
setting, or read the audit log
[repo://docs/design/admin-console.md#L174-L204].

## Capability model

- `users` gained `is_admin INTEGER NOT NULL DEFAULT 0` and
  `admin_pin_hash TEXT NOT NULL DEFAULT ''`; the migration backfills only the
  existing owner and never invents an admin PIN
  [repo://internal/store/sqlite.go#L20-L25, repo://internal/store/sqlite.go#L370-L405,
  repo://internal/store/admin_migration_test.go#L45-L72].
- The admin PIN is a separate secret from the login PIN, hashed with the same
  argon2id path; an account with `is_admin = 0` or an empty admin hash fails
  elevation with `admin_forbidden`
  [repo://internal/store/store.go#L38-L43, repo://internal/httpapi/admin.go#L150-L160].
- The session carries an `Admin` flag mirrored from the user row, so
  `RequireAdmin` can reject members and guests with `403 admin_forbidden`
  without another query [repo://internal/store/store.go#L60-L64,
  repo://internal/httpapi/admin.go#L88-L104].
- The admin-PIN budget is keyed `"admin:"+userID`, which keeps a wrong admin PIN
  from spending the household's login budget
  [repo://internal/httpapi/admin.go#L27-L36, repo://internal/httpapi/admin.go#L131-L142].

## Elevation

Elevation is a short unlock stored on the session row, not a second login:

1. `POST /api/admin/elevate` verifies the admin PIN, sets
   `sessions.elevated_at`, records `auth.elevate` in the audit log, and answers
   `{elevatedUntil}` [repo://internal/httpapi/admin.go#L126-L190].
2. `POST /api/admin/lock` clears the window without ending the session
   [repo://internal/httpapi/admin.go#L192-L216].
3. `RequireAdminElevation` compares `AdminElevatedAt` against
   `auth.admin_elevation_seconds` read from the policy row on every request, so a
   PATCH takes effect on the next call without a restart
   [repo://internal/httpapi/admin.go#L106-L124,
   repo://internal/config/policy.go#L179-L198].
4. The compiled default is ten minutes
   [repo://internal/auth/session.go#L13-L16]; `FLO_ADMIN_ELEVATION_TTL` and
   `auth.admin_elevation_seconds` clamp to 1m–1h.

Route gates: elevation is `POST /api/admin/elevate` only. Settings writes and
provider/usage reads also require elevation; plain reads (`config`, `audit`)
need only `is_admin` [repo://internal/httpapi/routes.go#L209-L232].

## Configuration policy

`internal/config/policy.go` classifies every `FLO_*` variable into one of three
classes: `runtime` (a database row may override the environment and the consumer
re-reads it), `restart` (the process owns it), and `admin-forbidden` (changing it
would move a security boundary, so it is environment-only)
[repo://internal/config/policy.go#L20-L31]. Each resolved value reports its
source (`db`, `env`, `default`) and whether it is editable
[repo://internal/config/policy.go#L179-L258, repo://internal/config/policy.go#L400-L415].

`PATCH /api/admin/settings` validates every entry (`ValidateWrite`) and then the
whole batch (`ValidateBatch`); the settings rows and the audit row commit in one
transaction, so a partially applied form is impossible
[repo://internal/httpapi/admin.go#L232-L293,
repo://internal/config/policy.go#L279-L333]. `POST /api/admin/settings/:key/reset`
deletes the household row so the environment or default applies again
[repo://internal/httpapi/admin.go#L295-L332].

## Audit log

`internal/admin` is deliberately outside `internal/httpapi` so future CLI or
maintenance jobs use the same writer. `Record` receives an already-non-secret
`Detail` map and still redacts as defence in depth: any key containing `pin`,
`hash`, `secret`, `token`, `password`, `credential`, or `key` becomes
`[redacted]`, and a detail payload over 4 KB is replaced by
`{"truncated":true}` [repo://internal/admin/audit.go#L38-L89].

`GET /api/admin/audit?limit&before` returns newest-first rows, caps `limit` at
200, and requires an RFC3339 `before` cursor when paging
[repo://internal/httpapi/admin.go#L334-L380]. Each mutation writes its own audit
row in the same transaction as the change, including `setting.update` and
`setting.reset` [repo://internal/httpapi/admin.go#L268-L290,
repo://internal/httpapi/admin.go#L310-L330].

## What exists today

Built: elevation, config view, settings patch/reset, provider settings and usage
under `/api/admin`, and the audit read. The first-build extras planned on
2026-12-10 — database size, trusted-proxy readout, music rescan with skip
reasons, and a per-user history purge — are specified but not implemented yet
[repo://docs/design/admin-console.md#L402-L414].

## Related pages

- [Auth, policy, and tools](../backend/auth-and-tools.md)
- [Configuration and environment](../configuration/environment.md)
