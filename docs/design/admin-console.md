# Admin Console — plan and design

Status: approved design, not implemented. Decide nothing here that is already decided below.

Companion sources: `docs/design/DESIGN.md` §5 (contracts), §7, §9 (invariants), §10; `docs/design/requirements.md` R-14, R-21, R-22; `AGENTS.md`; `PROJECT-ROADMAP.md`.

Scope: one admin surface (server + UI) for household settings, per-user credentials, PINs, sessions, and recognition templates, for `/home/cepheus/code/repos/flo-ai-assistant`. Non-goals in §9. Every claim below is tied to code I read; anything not derivable is marked `OPERATOR DECISION` — §10 records the operator's answers.

---

## 0. Constraints the design is built on (not negotiable)

| Rule | Source |
|---|---|
| One app container, one SQLite volume, modular monolith, no new services/languages | `AGENTS.md` "Keep one app container…"; `docs/design/DESIGN.md` §9 inv 1 |
| Monochrome only: white canvas, black-and-white, mono captions, drawer idiom, no chart library | `AGENTS.md` "Preserve the minimalist monochrome UI"; `DESIGN.md` §9 inv 5 |
| Secrets server-side; per-user credentials AES-256-GCM in SQLite under `FLO_DATA_KEY`; never echoed to the browser | `AGENTS.md` "Secrets stay server-side"; `internal/auth/crypto.go`; `internal/tools/credentials.go:27-31` |
| Recognition is a hint, never authorization; templates encrypted; explicit enroll, per-person delete, no undo | `AGENTS.md`; `DESIGN.md` §9 inv 2 |
| Destructive writes need an actor-bound confirmation with a spoken summary | `AGENTS.md` "Tool calls are live behind the confirmation gate"; `internal/tools/confirmation.go` |
| Config errors fail closed with a typed error, never silently weaken auth | `AGENTS.md`; `internal/auth/session.go:38-49`; `internal/config/config.go:130-145` |
| Teaching example, one household — not an IAM product | `AGENTS.md` "Project Purpose"; `PROJECT-ROADMAP.md` scope-creep list |
| Telegram-style scope gate: new feature only when the operator asks | `PROJECT-ROADMAP.md` "A new phase or feature is added only if the operator explicitly requests it" — satisfied by this request + this doc |

Consequence for the repo: admin console becomes **Phase 10** and adds `R-26…R-30` / `D-030…` to `docs/design/requirements.md` (which today stops at R-25 / D-029 and has no admin requirement at all).

---

## 1. Decisions needed before code

Each has a recommended default and the cost of the other branch. Nothing here can be derived from the repo.

**(a) Admin authentication — `OPERATOR DECISION`**
- Recommended: admin is a **capability on a member row** (`users.is_admin`) gated by a **separate admin PIN** (`users.admin_pin_hash`) plus a short **elevation window** on the session (`sessions.admin_elevated_at`, default 10 min). Login PIN ≠ admin PIN.
- Why: the tablet is shared and the login PIN is typed in front of the household; it is the least secret in the house. `Allows` today checks only role + `AuthorizedAt` (`internal/auth/session.go:31-49`), so binding "admin" to the login PIN means anyone who watched a login can rewrite every PIN.
- Other branch (reuse the owner PIN): ~1 day less work, no elevation UI, but one shoulder-surfed PIN = full identity takeover of every member.
- Second factor (TOTP/WebAuthn): **rejected for now** — new dependency, enrollment surface, and backup-codes story; contradicts "teaching example". Consequence: an admin PIN can be brute-forced, so it must share the PIN limiter (`internal/httpapi/auth.go:520-630`) and be 6-12 digits, not 4 (see §2 `auth.admin_pin_min_length`).

**(b) Where settings live — `OPERATOR DECISION`**
- Recommended: **hybrid with DB > env > compiled default for runtime-editable keys only**, and env-only (DB override ignored, shown as `ignored`) for restart-required and admin-forbidden keys. The effective-config view always shows the shadowed env value, and `POST /api/admin/settings/:key/reset` deletes the DB row to fall back to env.
- Why: the operator's last deliberate write wins; editing `.env` requires a restart, so it is the *older* deliberate action. Shadowed-value display kills the surprise.
- Other branch (env wins): `.env` is the only truth, DB rows are advisory, and a rebuild from compose silently reverts household changes — worse for an appliance with no shell in the living room.

**(c) Can an admin reset another member's PIN without knowing the old one — `OPERATOR DECISION`**
- Recommended: **yes**, with three guards: (i) new PIN typed twice, never returned or logged; (ii) the target's sessions are revoked in the same transaction (`store.DeleteSessionsForUser`, `internal/store/sessions.go:136`); (iii) an `admin_audit` row naming actor, target, and timestamp.
- Other branch (must know old PIN): a forgotten PIN bricks the account until the operator hand-edits SQLite — contradicts "easy to operate, back up, and explain". Cost of the recommended branch: an admin can impersonate any member; accepted, because an admin can already read that member's credentials list and reset the PIN via SQLite by hand.

**(d) Audit storage — `OPERATOR DECISION`**
- Recommended: **new `admin_audit` table**, not `tool_audit`.
- Why: `tool_audit` is deleted by the 15-day retention sweep (`internal/store/sqlite.go:465`) and its `user_id` is `NOT NULL REFERENCES users(id) ON DELETE CASCADE` (`internal/store/sqlite.go:65-72`) — identity-history rows would vanish after 15 days and would be deleted along with the user you just removed. Admin audit must outlive both.
- Other branch (reuse `tool_audit`): zero migration, but you lose the record of "who deleted whom" exactly when you need it.

**(e) Route vs drawer — `OPERATOR DECISION`**
- Recommended: **drawer panel**, `type Drawer = "none" | "chat" | "usage" | "admin"` (`src/App.tsx:61`), with optional hash mirroring (`#/admin`) added later without a router dependency.
- Why: there is no router in `package.json`, the drawer is a documented single-slot invariant (`src/App.tsx:172-175`), and the SPA fallback that would serve a real route is `NoRoute` (`internal/httpapi/routes.go`). A real route adds a second navigation model to a one-screen appliance.
- Other branch (`#/admin` deep link): hand-rolled `hashchange` handling inside `App.tsx`, ~40 lines, plus deciding what `/` shows when the drawer is closed. Do it only if the operator wants bookmarkable admin.

**(f) Are per-user settings a real feature — `OPERATOR DECISION`**
- Recommended: per-user **artifacts only** — credentials, recognition templates, PIN/admin-PIN, display name, role, sessions/devices, and the already-per-user PIN budget (`pinLimiter.users map[string][]time.Time`, `internal/httpapi/auth.go:520-530`). No per-user model/TTS/limits table.
- Why: model selection is role-based in exactly one place (`internal/httpapi/chat.go:136-139`) and TTS in one place (`internal/httpapi/chat.go:197`); a third precedence axis (env → household → user) makes every read site a 3-level lookup.
- Other branch (true per-user settings table): reusable `settings` table already exists but is user-scoped with `PRIMARY KEY (user_id, key)` and an FK to `users` (`internal/store/sqlite.go:115-120`), so it cannot hold a global row and would need a second table anyway; plus every consumer must learn the extra level.

**(g) Do the existing `[ definições ]` drawer and the admin settings form coexist — `OPERATOR DECISION`**
- Recommended: **admin absorbs `[ definições ]`**. One settings home: the provider key, per-role model selection and the usage gauges become tabs of the admin panel, the top-bar `[ definições ]` entry disappears, and `Drawer` loses `"settings"`.
- Why: both surfaces write the same keys and both gate on the same column (`sessions.admin_elevated_at` — `internal/httpapi/settings.go:109`, `auth_middleware.go:89`), so keeping both means two PIN prompts, two validation paths and two places where a stale row can be read. The household does not need a one-tap provider switch; it needs one place that is obviously the place.
- Other branch (keep both): zero frontend churn now, permanent duplicate-write surface. Rejected by the operator 2026-12-10.

**Also needing an answer but low-risk (defaults proposed, no branch analysis):** elevation TTL 10 min; admin PIN length 6-12; retention interval stays env-only; `guest.allowed` becomes editable; dead integration env vars shown as `unused` (§2).

---

## 2. Configuration inventory

Current read points: `internal/config/config.go:71-150` (`LoadFrom`), `cmd/flo/main.go:28,96,147`, `.env.example`. Runtime scan of every consumer matters more than the loader: a value is only "runtime-editable" if the consumer re-reads it after startup.

Classes: **RE** = runtime-editable (DB may override), **RR** = restart-required (process-owned), **AF** = admin-forbidden.

| Variable | Class | Owner / read site | Validation when set from DB | Note |
|---|---|---|---|---|
| `FLO_ADDR` | RR | infra; `main.go:151` | n/a — not editable | listen address |
| `FLO_DB_PATH` | RR | infra; `main.go:96` (`store.Open`) | n/a | moving it = new empty household |
| `FLO_WEB_DIR` | RR | infra; static serving | n/a | |
| `FLO_ENV_FILE` | RR | infra; `main.go:28` | n/a | |
| `FLO_DATA_KEY` | AF | secret; `config.go:130-145` (must decode to 32 bytes) | never editable | effective view prints `set` + `32 bytes`, never the value |
| `GEMINI_API_KEY` | AF | secret; `config.go:102` | never editable | effective view prints `set`/`unset` |
| `FLO_SECURE_COOKIES` | AF | security posture; `auth.go:474-488` | never editable | an admin able to set this false downgrades the cookie |
| `FLO_ALLOWED_ORIGINS` | AF | origin policy; `config.go:89`, `live.go:89-91`, `frames.go:172` | never editable | widening this creates a cross-origin admin surface |
| `FLO_TRUSTED_PROXIES` | AF | IP attribution; `config.go:92`, router `SetTrustedProxies` | never editable | a forged `X-Forwarded-For` defeats the per-IP PIN bucket |
| `FLO_RETENTION_INTERVAL` | RR + AF-for-`0` | `main.go:147`, `main.go:376-392` | read-only; `0` refused | deleting history sooner/later is a data-lifecycle decision, not an admin toggle |
| `FLO_BOOTSTRAP_OWNER_PIN`, `FLO_BOOTSTRAP_WIFE_PIN`, `..._NAME` | AF | one-shot seed; `bootstrap.go:23-45` | never editable | shown as `consumed` once `users` is non-empty |
| `FLO_CHAT_MODEL` | RE | `chat.go:136` (per request) | `^[a-z0-9.\-]{3,64}$`; invalid → keep previous, typed `setting_invalid_type` | |
| `FLO_GUEST_MODEL` | RE | `chat.go:137-139` | same | |
| `FLO_LIVE_MODEL` | RE | live bridge start (`live.go:80-140`) | same | affects the **next** `/live` socket |
| `FLO_GUEST_LIVE_MODEL` | RE | as above | same | |
| `FLO_TTS_MODEL` | RE | `chat.go:197` | same | |
| `FLO_TTS_VOICE` | RE | `chat.go:197` | `^[A-Za-z]{2,32}$` | |
| `FLO_TTS_ENABLED` | RE | `chat.go` | bool | |
| `FLO_SEARCH_MODEL` | RR (today) | `adapters/all.go:56-60` at registry construction | shape only, applied at restart | becomes RE in phase P3 if adapters take a policy getter |
| `FLO_IMAGE_MODEL` | RR (today) | `adapters/all.go:61` | same | |
| `FLO_AUTH_TTL` | RE | today `auth.go:85` captures it at startup → phase P3 moves the read into `issueMemberSession` (`auth.go:423`) | `[300s, 43200s]`; invalid → compiled default 1h (`config.go:DefaultAuthTTL`) | requirement R-21: "takes effect on next authorization" |
| `FLO_BIND_IP` | RR | compose only (`compose.yaml` ports), not read by Go | n/a | |
| `GOOGLE_SEARCH_API_KEY`, `GOOGLE_SEARCH_ENGINE_ID`, `GOOGLE_MAPS_API_KEY`, `TICKTICK_CLIENT_ID`, `TICKTICK_CLIENT_SECRET`, `INFOMANIAK_API_TOKEN` | AF | **no Go/TS consumer** (grepped); removed from `.env.example` | not shown | the operator's "logins for integrations" is *not* served by these; see §5 credentials |
| `APP_URL`, `NODE_ENV` | AF | no consumer | shown `unused` | |
| `DISABLE_HMR` | AF | `vite.config.ts` only | shown `unused` in prod | |

**DB-only policy keys** (no env counterpart; all clamped, all fail to the compiled default, never to zero/unlimited):

| Key | Default | Clamp | Consumer |
|---|---|---|---|
| `auth.pin_max_failures` | 5 (`auth.go:26`) | 3–20 | `pinLimiter.max` |
| `auth.pin_window_seconds` | 600 (`auth.go:27`) | 60–3600 | `pinLimiter.window` |
| `auth.pin_ip_max_failures` | 20 (`auth.go:28-33`) | 3–60 **and ≥ `auth.pin_max_failures`** | `pinLimiter.ipMax` |
| `auth.pin_unknown_max_failures` | 60 (`auth.go:35-37`) | 3–180 | `pinLimiter.unknownMax` |
| `auth.session_ttl_seconds` | `FLO_AUTH_TTL` | 300–43200 | `issueMemberSession` |
| `auth.admin_elevation_seconds` | 600 | 60–3600 | `AllowsAdmin` |
| `auth.admin_pin_min_length` | 6 | 6–12 | admin-PIN write path (must be ≤12 because `auth.ValidatePIN` caps at 12, `internal/auth/pin.go:23,39-44`) |
| `guest.allowed` | true (`auth.go:168`) | bool | `GET /api/auth/config`, `POST /api/auth/guest` |

**Precedence, exactly:** for a key classified RE the resolver returns `db row` → else `env` → else `compiled default`, and reports `source`. For RR/AF the resolver returns `env` → `compiled default` and reports `ignored: true` when a DB row exists, so the panel can say "household row ignored; env-owned". `FLO_AUTH_TTL` set in `.env` while a DB `auth.session_ttl_seconds` row exists resolves to the DB value with `shadowedEnv: "1h"` shown; nothing silently reverts on restart.

**Fail-closed rule (one function, one test):** `internal/config/policy.go` exposes `Resolve(key) (Value, Source, error)`. Any parse error, out-of-clamp value, or unknown dtype returns the **compiled default plus `policy_invalid`** for *admin reads*, and the runtime path uses the default and never a zero value. Concretely: `auth.session_ttl_seconds = 0` would make `now.Before(ExpiresAt)` false for every session (`session.go:47-49`) and lock the household out; `auth.pin_max_failures = 0` would disable the limiter. Both must be impossible, hence clamps *and* default-on-error.

Cache: one `atomic.Pointer[Snapshot]` refreshed on every `PATCH` and lazily every 30 s; no per-request DB round trip on the auth hot path.

---

## 3. Data model

Migration approach in use today: `store.Open` → `Migrate` (`internal/store/sqlite.go:143-206`), which runs `migrateLegacySessions` → `migrateUsageEvents` → `ExecContext(schemaSQL)` (all `CREATE TABLE IF NOT EXISTS`, `sqlite.go:16-141`) → `migrateConversationDays`. Column additions follow `migrateConversationDays` (`sqlite.go:209-235`): `tableColumns` via `PRAGMA table_info` (`sqlite.go:318-345`) then `ALTER TABLE … ADD COLUMN … DEFAULT`. That ordering matters: `CREATE TABLE IF NOT EXISTS` never alters an existing table, so every *new column* needs an explicit migrator running **after** `schemaSQL`.

Add to `schemaSQL`:

```sql
CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    dtype      TEXT NOT NULL,          -- 'int' | 'bool' | 'string' | 'enum'
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_audit (
    id              TEXT PRIMARY KEY,
    actor_user_id   TEXT NOT NULL,     -- deliberately no FK: survives user deletion
    actor_device_id TEXT NOT NULL,
    action          TEXT NOT NULL,     -- 'user.create' | 'user.pin_reset' | 'setting.update' | ...
    target_kind     TEXT NOT NULL,     -- 'user' | 'setting' | 'credential' | 'template' | 'session'
    target_id       TEXT NOT NULL,
    outcome         TEXT NOT NULL,     -- 'ok' | 'denied' | 'error'
    detail          TEXT NOT NULL DEFAULT '{}',  -- redacted JSON; never pins/hashes/secrets
    request_id      TEXT NOT NULL,
    created_at      TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_admin_audit_created ON admin_audit(created_at);
```

`app_settings` is deliberately **not** the existing `settings` table: that one is user-scoped with `PRIMARY KEY (user_id, key)` and an FK to `users` (`sqlite.go:115-120`), already used for the music gain key (`internal/tools/adapters/music/music.go:52`). Absence of a row is the "use env/default" signal, which makes reset a `DELETE`.

New columns via `migrateAdminColumns(ctx, db)` (new function, called last inside `Migrate`, `sqlite.go:189-206`):

- `users.is_admin INTEGER NOT NULL DEFAULT 0`
- `users.admin_pin_hash TEXT NOT NULL DEFAULT ''` (empty = no admin PIN → elevation impossible → fail closed)
- `sessions.admin_elevated_at TEXT NOT NULL DEFAULT ''`
- `biometric_templates.created_at TEXT NOT NULL DEFAULT ''` — only so the template list can be ordered; the table today has `id, user_id, kind, encrypted_blob` (`sqlite.go:51-56`). If the operator prefers no schema change here, the list returns `id, kind` unordered. `OPERATOR DECISION` (trivial).

Backfill: on first migration set `is_admin = 1` for the single `owner` row when exactly one owner exists (`UPDATE users SET is_admin = 1 WHERE id = (SELECT id FROM users WHERE role='owner' ORDER BY id LIMIT 1)` guarded by `COUNT(*)=1`). No PIN is invented — `admin_pin_hash` stays empty until the operator sets one through the console, so a fresh upgrade cannot be elevated at all (fail closed) and prints a startup line "admin console locked: no admin PIN set".

Per-user limit columns: **none.** The PIN budget is already keyed per user id in memory (`auth.go:520-530`), so per-user limits need no schema.

Live-DB safety: `SetMaxOpenConns(1)` (`sqlite.go:161`) serializes writers; `ALTER TABLE ADD COLUMN` with a constant default is safe on SQLite ≥ 3.24 and does not rewrite rows; run the whole `migrateAdminColumns` inside one `BeginTx`. Test both directions: `Migrate` twice is a no-op, and opening a DB created with the current `schemaSQL` minus the new columns adds them with defaults (precedent: `internal/store/sqlite_test.go` already builds legacy tables and asserts the migration fixes them).

---

## 4. Authorization model

**Capability, not role.** A fourth role string would break four load-bearing switches: `AllowsAt` (`internal/auth/session.go:38-49`), `knownRole` (`internal/tools/registry.go:275-277`), `allowsSpec` (`registry.go:291-301`), and `validateBootstrapUser` (`internal/store/bootstrap.go:88-95`). A `role="admin"` actor would get zero tools and fail bootstrap validation.

- `auth.AuthSession` gains `Admin bool` and `AdminElevatedAt time.Time` (`internal/auth/session.go:15-28`); `store.Session` gains the same two fields, filled by `SessionByID` (`internal/store/sessions.go:69-82`) with a `LEFT JOIN users ON users.id = sessions.user_id`. Mapping happens in `validateSessionID` (`internal/httpapi/auth_middleware.go:94-114`). Guests have no `users` row (`store.go` Session doc: "UserID is empty for guests"), so `Admin` is false by construction.
- New method:
  ```go
  // AllowsAdmin reports whether this session may administer the household.
  // It is independent of Allows(private): admin is a separate, shorter authority.
  func (s AuthSession) AllowsAdmin(now time.Time) bool
  ```
  = `s.Admin && s.AdminElevatedAt != (time.Time{}) && now.Sub(s.AdminElevatedAt) < elevationTTL && now.Before(s.ExpiresAt)`.
- Middleware chain for `/api/admin/*`: `RequireSession` (`auth_middleware.go:32`) → `RequireAdmin()` → for non-GET, `RequireElevation()`. Both new middlewares live in `auth_middleware.go` next to `RequireMember` (`:57`).
- Exact codes:
  - missing/expired cookie → 401 `unauthenticated`
  - wrong/absent `X-Flo-Device` → 401 `device_mismatch`
  - guest session → 403 `admin_forbidden`
  - member without `is_admin` → 403 `admin_forbidden`
  - admin, no live elevation → 403 `elevation_required`
  - wrong admin PIN at `POST /api/admin/elevate` → 401 `invalid_admin_pin`, rate-limited with its own bucket keyed `"admin:"+userID` so a bad admin PIN cannot spend the login budget
- `/live` enforcement: admin actions are **not tools**, so nothing is registered and `Declarations` (`registry.go:124-157`) cannot emit them; the live confirm path (`live.go:470-530`) resolves only `tools.Manager` request ids (`registry.go:194-232`), and `POST /api/admin/confirm` uses a separate manager (§5) — therefore a spoken "yes" can never approve an identity change. The socket already revalidates its session every 60 s (`live.go:38-40,289-300`), so a revoked admin loses `/live` on the next tick, and elevation expiry is checked per admin request rather than per socket.
- Last-admin and self rules, all enforced inside the mutation's transaction:
  - clearing `is_admin`, `admin_pin_hash`, or deleting a user when `SELECT COUNT(*) FROM users WHERE is_admin=1` would fall to 0 → 409 `last_admin`
  - deleting yourself → 409 `self_delete`
  - self-demotion allowed when another admin exists; the acting session's elevation is cleared in the same statement
  - a member cannot set their own `is_admin` (only an elevated admin may grant it)
- What a guest sees: no `[ admin ]` button (`src/App.tsx:1174` `!isGuest` guard), `admin:false` in the session view, 403 `admin_forbidden` on every route, and the panel is unreachable because `drawer === "admin"` is only set from that button.

---

## 5. API surface

All routes are concrete (the router has a real `/api/chat` route, so no `/api/*path` catch-all is possible — `internal/httpapi/routes.go` comment). Every response uses `writeAPIError` (`auth_middleware.go:118-126`) → `{"error":{"code","message","requestId"}}`, and success bodies are plain JSON wrapped by the existing `apiResponseHeaders` (`Cache-Control: no-store` for `/api`, `X-Request-Id`). Bodies: `http.MaxBytesReader` at `maxAdminBodyBytes = 8<<10`, decoded with `DisallowUnknownFields` like `decodeAuthBody` (`auth.go:490-497`).

**Confirmation protocol for destructive admin actions** (mirrors `/api/tools` + `/api/tools/confirm`, `internal/httpapi/tools.go:29-98`): first call returns **202** `{"confirmation":{"requestId","action","prompt","target"}}` and mutates nothing; `POST /api/admin/confirm {"requestId","approve"}` executes or discards and returns `{"result":{…}}`. Manager: new `internal/admin/confirm.go` with the same invariants as `tools.Manager` (`internal/tools/confirmation.go:95-140`: actor+device binding, 5-min TTL, single-use, per-actor cap) but a **separate instance**, because `tools.Manager` is reachable from the chat surface and must never approve an identity change.

| # | Method + path | Request | Response | Gate |
|---|---|---|---|---|
| 1 | `POST /api/admin/elevate` | `{pin}` or `{pin,confirm}` | `{elevatedUntil}` | admin PIN, rate-limited; the `confirm` form defines a missing PIN |
| 1a | `GET /api/admin/state` | — | `{adminPinSet,elevatedUntil?}` | admin; read-only |
| 2 | `POST /api/admin/lock` | — | 204 | drops elevation only |
| 3 | `GET /api/admin/config` | — | `{rows:[…]}` | admin; read-only |
| 4 | `PATCH /api/admin/settings` | `{settings:[{key,value}]}` | `{rows:[…]}` | admin+elevated |
| 5 | `POST /api/admin/settings/:key/reset` | — | `{row}` | admin+elevated |
| 6 | `GET /api/admin/users` | — | `{users:[…]}` | admin |
| 7 | `POST /api/admin/users` | `{id?,displayName,role,pin,isAdmin}` | 201 `{user}` | admin+elevated |
| 8 | `GET /api/admin/users/:id` | — | `{user}` | admin |
| 9 | `PATCH /api/admin/users/:id` | `{displayName?,role?,isAdmin?}` | `{user}` | admin+elevated |
| 10 | `DELETE /api/admin/users/:id` | — | 202 → confirm | admin+elevated + confirm |
| 11 | `POST /api/admin/users/:id/pin` | `{pin}` | 202 → confirm | admin+elevated + confirm |
| 12 | `POST /api/admin/users/:id/admin-pin` | `{pin}` or `{clear:true}` | 202 → confirm | admin+elevated + confirm |
| 13 | `GET /api/admin/users/:id/credentials` | — | `{credentials:[{provider,updatedAt}]}` | admin |
| 14 | `PUT /api/admin/users/:id/credentials/:provider` | `{secret}` | 204 | admin+elevated |
| 15 | `DELETE /api/admin/users/:id/credentials/:provider` | — | 202 → confirm | admin+elevated + confirm |
| 16 | `GET /api/admin/users/:id/templates` | — | `{templates:[{id,kind}]}` | admin |
| 17 | `DELETE /api/admin/users/:id/templates/:templateId` | — | 202 → confirm | admin+elevated + confirm (no undo) |
| 18 | `GET /api/admin/sessions` | — | `{sessions:[{userId,deviceId,role,mode,expiresAt,authorizedAt,elevated}]}` | admin |
| 19 | `POST /api/admin/users/:id/revoke` | — | 204 | admin+elevated, audited, no confirm |
| 20 | `POST /api/admin/devices/:deviceId/revoke` | — | 204 | as above |
| 21 | `GET /api/admin/audit?limit=&before=` | — | `{rows:[…]}` | admin |
| 22 | `POST /api/admin/confirm` | `{requestId,approve}` | `{result}` | admin+elevated |
| 23 | `GET /api/admin/status` | — | `{build,startedAt,uptimeSeconds,db,retention,music,catalogue}` | admin |
| 24 | `GET /api/admin/network` | — | `{remoteAddr,clientIP,trusted,trustedProxies,forwardedFor}` | admin |
| 25 | `POST /api/admin/music/rescan` | — | `{tracks,skipped:[{path,reason}],scannedAt}` | admin+elevated |
| 26 | `GET /api/admin/music/skipped` | — | `{files:[{path,reason}],scannedAt}` | admin |
| 27 | `DELETE /api/admin/users/:id/history` | — | 202 → confirm | admin+elevated + confirm |

Shapes worth pinning:

```json
// GET /api/admin/config row
{"key":"FLO_AUTH_TTL","settingKey":"auth.session_ttl_seconds","value":"1h","raw":"3600",
 "source":"db","class":"runtime","editable":true,"shadowedEnv":"2h",
 "validation":{"min":300,"max":43200,"unit":"s"},"updatedBy":"u_owner","updatedAt":"…",
 "secret":false}
// secret rows (FLO_DATA_KEY, GEMINI_API_KEY): {"value":"set","bytes":32,"secret":true,"editable":false}
// user row
{"id":"u_owner","displayName":"Owner","role":"owner","admin":true,"adminPinSet":true,
 "sessions":2,"credentialProviders":["calendar"],"templates":1}
// 202 confirmation
{"confirmation":{"requestId":"adm_req_…","action":"user.pin_reset","prompt":"Reset the PIN for Wife?","target":"u_wife"}}
```

Read/never-write rules:
- `GET …/credentials` returns provider names only. Plaintext never leaves the resolver (`internal/tools/credentials.go:27-31`), and the ciphertext never leaves the store: `store.GetCredential` (`internal/store/credentials.go:47-71`) is the only reader and its result is decrypted only by `Resolver.Resolve`. The admin read path uses a new `store.CredentialProviders(ctx, userID)` (`SELECT DISTINCT provider …`), not `GetCredential`.
- Writes encrypt in the handler with `auth.Encrypt(dataKey, secret)` then `store.SetCredential` (`internal/store/credentials.go:12-45`), which replaces inside a transaction. The response is 204 — no echo, ever, matching the "no `dataBase64` in the projection" idiom of `internal/httpapi/chat_tools.go:125-180`.
- Provider allowlist is server-side: `calendar`, `todo`, `music`, `search`, `maps`, `images` (the six adapters in `internal/tools/adapters/all.go:44-62`); anything else → 400 `credential_invalid`. Note honestly in the UI: today the adapters are constructed with global keys (`adapters.Config{GeminiAPIKey, SearchModel, ImageModel}`, `all.go:20-24`) and only `Resolver` exists (`credentials.go:35`), so a stored credential has **no consumer yet** — this surface is provisioning for a later adapter refactor. `OPERATOR DECISION`: ship it as write-only provisioning, or drop credential CRUD from phase 1 and land it with the adapter that reads it.
- Setting writes: unknown key → 400 `unknown_setting`; RR/AF key → 400 `setting_not_editable`; type/clamp failure → 400 `setting_out_of_range` / `setting_invalid_type`. `PATCH` is all-or-nothing in one transaction.
- Typed codes used: `bad_request, unauthenticated, device_mismatch, admin_forbidden, elevation_required, invalid_admin_pin, too_many_attempts, unknown_setting, setting_not_editable, setting_out_of_range, setting_invalid_type, user_exists, user_not_found, invalid_role, invalid_pin, last_admin, self_delete, credential_invalid, template_not_found, confirmation_required, confirmation_expired, confirmation_mismatch, policy_invalid, store_unavailable, internal_error`.

**Absorbed settings surface (operator decision 2026-12-10).** The five existing owner routes move under the admin prefix and keep their handlers: `POST /api/settings/elevate` → `POST /api/admin/elevate` (which additionally requires `is_admin`, the only behavioural change), `GET /api/settings/provider` → `GET /api/admin/provider`, `PUT /api/settings/provider/key` → `PUT /api/admin/provider/key`, `PATCH /api/settings/provider` → `PATCH /api/admin/provider`, `GET /api/settings/usage` → `GET /api/admin/usage`. `/api/settings/*` is removed rather than aliased: nothing outside `src/components/SettingsPanel.tsx` calls it, so an alias would only preserve a surface the operator just deleted. Elevation is one column and one TTL for both halves, so the provider tab and the settings tab share a single unlock.

**How the first admin PIN exists (2026-12-12).** Nothing provisions `users.admin_pin_hash` on a fresh install or an upgrade: bootstrap hashes login PINs only and the migration deliberately invents no admin secret, so every account — the owner included — hit 403 `admin_forbidden` and the console could never be entered. The shipped rule is a one-time definition on the unlock call: while the hash is empty, `POST /api/admin/elevate {pin,confirm}` stores `auth.HashPIN(pin)` for the signed-in admin, records audit action `admin.pin.set` (target `user`), and elevates in the same request. `confirm` must equal `pin` (400 `admin_pin_mismatch`) and `pin` must satisfy `auth.admin_pin_min_length`–12 digits (400 `admin_pin_invalid`); a mismatch stores nothing, so a typo cannot lock the console. Once the hash exists the branch is gone: a second `{pin,confirm}` pair is verified like any other attempt and a wrong one returns 401 `invalid_admin_pin`. `GET /api/admin/state` exists only so the drawer can draw "choose the PIN" instead of "unlock" (the owner session is the proof of identity available before the secret exists — the split starts at first use, and this is the accepted cost of a console that cannot be provisioned any other way). Recovery from a lost or mistyped admin PIN is still the SQLite path (`UPDATE users SET admin_pin_hash='' …` then define it again).

**Correction (2026-12-12).** The move shipped the backend half only: `src/api/client.ts` kept calling `/api/settings/*`, so the model, usage and music panels sat on "a carregar…" against a 404 until the client was repointed at `/api/admin/*`. The reason the miss was invisible is the same reason it was predicted: the drawer reaches the routes through one wrapper, not through literal `fetch` calls, so a grep of the panel found nothing. `TestFrontendCallsOnlyRoutesThatExist` (`internal/httpapi/routes_test.go`) now reads the client's path literals and fails if any of them is unregistered. Unrelated to the move: the music tab's "Define FLO_SOULBEET_MCP_URL" line is the unconfigured state, not an error.

Shapes worth pinning for the new reads:

```json
// GET /api/admin/status
{"build":{"version":"…","commit":"…","builtAt":"…"},"startedAt":"…","uptimeSeconds":98123,
 "db":{"bytes":1048576,"walBytes":40960,"path":"/data/flo.db"},
 "retention":{"intervalSeconds":86400,"lastSweepAt":"…","nextSweepAt":"…","lastDeleted":3},
 "music":{"tracks":142,"skipped":2,"scannedAt":"…"},
 "catalogue":{"somafm":{"refreshedAt":"…","stale":false},"radio":{"refreshedAt":"…","stale":true}}}
// GET /api/admin/network
{"remoteAddr":"172.17.0.1:51234","clientIP":"192.168.10.5","trusted":true,
 "trustedProxies":["192.168.10.2","172.17.0.1"],"forwardedFor":["192.168.10.5"]}
```

`db` comes from `os.Stat` on `FLO_DB_PATH` and its `-wal` sibling, never from a query. `retention` reads the scheduler's last run and the configured interval (`main.go:376-392`) through a small shared holder, because the sweep lives in `cmd/flo` and the handler does not. `catalogue` reports the background refreshers' last success — the SomaFM snapshot refresher and the radio-browser cache — and `stale` is `refreshedAt` older than the refresh interval, which is the one piece of that block that can legitimately be `null` on a cold start. `network.clientIP` is `c.ClientIP()` and `trusted` is whether `remoteAddr` matched `FLO_TRUSTED_PROXIES`; the panel prints the answer, it never changes the configuration.

`music/skipped` needs a small backend change: `music.Scan` (`internal/music/library.go:92`) drops non-audio files and unreadable entries with a log line only, so `Library` gains `skipped []Skipped{Path,Reason}` and `Index` republishes it atomically with the tracks. Reasons stay a closed set (`extension`, `unreadable`, `too_large`, `symlink`) so the panel can group them without parsing prose.

Route registration: a single `registerAdminRoutes(r *gin.Engine, deps RouterDeps)` called from `NewRouterWithDeps` next to the existing auth block, guarded by the same `deps.Auth != nil` check so a nil-auth router still answers 503 `auth_unavailable` instead of 404.

---

## 6. Frontend

Component tree (all under the existing idiom: white canvas, `border-neutral-950`, `font-mono text-[10px] uppercase tracking-wide text-neutral-500` captions, `[ label ]` buttons, no charts):

```
src/App.tsx
├── Drawer = "none" | "chat" | "usage" | "admin"            // App.tsx:61
├── top bar: [ usage ]  [ admin ]  [ lock ]                  // App.tsx:1174-1189
└── drawer === "admin" && <AdminPanel …/>                    // sibling of App.tsx:1300-1328
    src/components/AdminPanel.tsx        aside w-full sm:w-[28rem], header "admin" + X
    ├── AdminGate.tsx                    elevation prompt (reuses PinPad.tsx idiom, admin PIN only)
    └── section tabs (mono, aria-pressed):
        [ settings ] [ provider ] [ users ] [ sessions ] [ audit ] [ status ]
        ├── admin/SettingsForm.tsx       one row per setting: key, value input, source badge
        │                                (env/db/default), caption "env-owned · restart", reset button
        ├── admin/UsersList.tsx          table like TelemetryPanel's DaysTable
        ├── admin/UserEditor.tsx         displayName, role, isAdmin, [ reset pin ] [ admin pin ]
        │   ├── PinResetForm.tsx         new + confirm, type=password, autocomplete="new-password"
        │   ├── CredentialForm.tsx       write-only secret + [ clear ]; lists provider names only
        │   └── TemplateList.tsx         id + kind + [ delete ] (no undo caption)
        ├── admin/SessionList.tsx        userId, deviceId (truncated), expires, [ revoke ]
        ├── admin/AuditLog.tsx           time, actor, action, target, outcome
        ├── admin/ProviderForm.tsx       SettingsPanel.tsx lifted in unchanged, minus its own gate
        ├── admin/UsagePanel.tsx         TelemetryPanel.tsx's gauges + CSV, reused
        ├── admin/StatusPanel.tsx        build, uptime, db/wal bytes, retention, catalogues
        └── admin/NetworkLine.tsx        clientIP, trusted, proxied-for — one mono line
    src/components/admin/MusicAdmin.tsx  track count, skipped files with reasons, [ rescan ]
    src/components/ConfirmationSheet.tsx  ← reused unchanged for every destructive action
```

Files to add: `src/components/AdminPanel.tsx`, `src/components/admin/{AdminGate,SettingsForm,UsersList,UserEditor,PinResetForm,CredentialForm,TemplateList,SessionList,AuditLog}.tsx`, `src/api/admin.ts`, plus `src/types.ts` additions (`AdminConfigRow`, `AdminUser`, `AdminSessionRow`, `AdminAuditRow`, `AdminConfirmation`). Files to modify: `src/App.tsx` (union, button, drawer mount, `admin` flag from session), `src/components/TopControlsMenu.tsx` (drop the `settings` entry and its gating), `src/api/client.ts` (only if shared fetch helpers are extracted; the admin client can be standalone), `src/auth/session.ts` (`AuthSession.admin`, `AuthSession.adminElevated`). Files to delete: nothing — `SettingsPanel.tsx` and `TelemetryPanel.tsx` are lifted into the admin panel rather than rewritten, which is the whole point of absorbing rather than duplicating.

Keyboard rules — `ConfirmationSheet` already implements all four: `cancelRef.current?.focus()` (`src/components/ConfirmationSheet.tsx:49`), focus return to the opener (`:38-44`), scoped Escape that stops propagation and never cancels while pending (`:60-73`), Tab trap (`:74-119`), and the sheet container itself is never an action target so Enter on the container does nothing (`:100-110`). Therefore:
- every destructive admin form must submit through `ConfirmationSheet`, never through the form's own submit button;
- no admin submit button may receive `autoFocus`;
- `AdminPanel` must not bind its own Escape handler while a sheet is mounted (the sheet's handler calls `stopPropagation`), and must return focus to `[ admin ]` on close;
- `AdminGate`'s PIN input must not be pre-filled and must clear on failure; the admin PIN is never persisted client-side (unlike `flo.deviceId` in `src/auth/session.ts:72-96`).

Staying out of the voice UI's way: the panel occupies the one drawer slot (`App.tsx:172-175`), so opening it cannot start a second live session; it never touches `stopLiveSession`, mic state, or `AvatarStage`. The "one slot" rule means opening `[ admin ]` while chat is open swaps panels; the footer FAB (`App.tsx:1280-1300`) still closes the drawer via `setDrawer("none")`. Settings writes are read per request server-side, so saving during a conversation does not interrupt it.

---

## 7. Security invariants and their tests

| Invariant | Proven by |
|---|---|
| Guests cannot reach any `/api/admin` route | `internal/httpapi/admin_test.go` — matrix over guest/unauthorized/member/admin sessions asserting 403 `admin_forbidden` (pattern: `internal/httpapi/auth_test.go` session matrix) |
| Members without `is_admin` are denied identically to guests (no capability inference from `role`) | same table test, asserting `role=owner && is_admin=0` → 403 |
| Admin without elevation is denied on every non-GET route | `admin_test.go` — 403 `elevation_required`; plus expiry test advancing the injected clock past `admin_elevation_seconds` |
| Status and network reads never leak a secret: `FLO_DATA_KEY`/`GEMINI_API_KEY` appear as `set`/`unset` only, and `network` echoes the header it received verbatim rather than resolving anything | `admin_test.go` — response bodies scanned for the key material that the test process set, mirroring the credential test |
| The absorbed provider routes are reachable only through admin: `/api/settings/*` answers 404 after the move, and `/api/admin/provider` denies members without `is_admin` | `admin_test.go` route table asserting 404 on the old paths and the 403 matrix on the new ones |
| A history purge deletes only the target member's conversations and messages, and is audited | `admin_test.go` seeds two members' histories, purges one, asserts the other is intact and `admin_audit.action = 'user.history_purge'` |
| A PIN is never returned, logged, or written to audit | `admin_test.go` asserts response bodies and `admin_audit.detail` contain neither the PIN nor `pin_hash`; `store.BootstrapUsers` precedent (`bootstrap.go:86`, "Messages name the field and the user id, never the PIN") |
| A stored credential is never readable over HTTP | `admin_test.go`: `GET …/credentials` returns providers only; asserted JSON has no `secret`/`blob` field. Store-level: `internal/tools/credentials_test.go:36-55` already pins plaintext-only-to-caller |
| One audit row per destructive action, in the same transaction | `internal/store/admin_audit_test.go` — force the audit insert to fail and assert the mutation rolls back (fail-closed audit) |
| Settings cannot disable auth or widen guest access | `internal/config/policy_test.go`: `auth.session_ttl_seconds=0`, `=-1`, `="abc"` all resolve to `DefaultAuthTTL`; `auth.pin_max_failures=0` resolves to 5; `guest.allowed` invalid → true; `FLO_SECURE_COOKIES`/`FLO_ALLOWED_ORIGINS`/`FLO_TRUSTED_PROXIES` report `editable:false` and reject `PATCH` with 400 `setting_not_editable` |
| Rate-limit values are bounded so the household cannot be locked out | `policy_test.go` clamp table (3–20 / 60–3600 / ip ≥ per-user / unknown ≤ 180) + `admin_test.go` asserting a rejected `PATCH` leaves the previous value (no partial write) |
| Admin cannot lock everyone out: last admin cannot be demoted, deleted, or lose the admin PIN | `internal/store/users_test.go` — attempt each path, expect 409 `last_admin`; concurrency variant runs two demotions against a 2-admin household and asserts exactly one succeeds |
| Idempotent, safe migration on a live DB | `internal/store/sqlite_test.go` — build the pre-admin schema, run `Migrate` twice, assert columns exist, `is_admin=1` for the single owner, and existing rows intact |
| Admin confirmation cannot be approved from the chat surface | `internal/admin/confirm_test.go` — approve a `tools.Manager` request id against the admin manager → `confirmation_mismatch`; and `admin_test.go` asserts `/api/tools/confirm` cannot resolve an admin request id |
| CSRF/origin posture on state-changing admin routes | Posture today: cookie is `HttpOnly` + `SameSite=Strict` (`auth.go:466-473`), no CORS middleware is installed, and every mutation requires the `X-Flo-Device` header (`auth_middleware.go:84-88`), which a cross-site form cannot set without a preflight that no route answers. Add defense-in-depth: on `/api/admin/*` require `Content-Type: application/json` (gin's `ShouldBindJSON` does not enforce it) and an `Origin` check reusing `OriginAllowed` (`internal/httpapi/frames.go:172`, `live.go:89-91`). Test: `admin_test.go` asserts 403 `origin_forbidden` for a mismatched `Origin`, 415 `bad_request` for `text/plain`, and that a missing `X-Flo-Device` is `device_mismatch` |
| Recognition delete is explicit and irreversible | `admin_test.go`: `DELETE …/templates/:id` returns 202 + prompt naming the person, executes only on approve, returns 404 `template_not_found` on replay |

No existing test or invariant is relaxed: `RequireMember` keeps `guest_history_denied` (`auth_middleware.go:57-69`), `AllowsAt` keeps denying unknown roles (`session.go:38-49`), and `SweepRetention` keeps its 15-day window and daily single-flight (`sqlite.go:426+`, `main.go:147`).

---

## 8. Migration and rollout

Each phase is independently committable and keeps `go test ./...`, `go run ./cmd/flo -config-check`, `bun run lint`, `bun run build` green (`AGENTS.md` Conventions).

**P0 — design record.** Add `docs/design/admin-console.md` (this document), append `R-26…R-30` / `D-030…` to `docs/design/requirements.md`, and a Phase 10 card to `PROJECT-ROADMAP.md`. Subject: `docs(design): record admin console plan and requirements`. Check: no code touched; roadmap scope gate now cites an approved request.

**P1 — schema.** `schemaSQL` additions + `migrateAdminColumns` + `Store` methods (`ListSettings/SetSettingTx/DeleteSetting`, `AppendAdminAudit`, `AdminCount`, `SetUserAdmin`, `SetAdminPINHash`, `SetPINHash`, `DeleteUser`, `CredentialProviders`, `ListTemplates`, `DeleteTemplate`, `ListSessions`, `AdminElevateSession`). Subject: `feat(store): add app_settings and admin_audit tables`. Check: `go test ./internal/store/...`; migration runs twice cleanly; audit insert failure rolls back.

**P2 — policy layer.** `internal/config/policy.go` with clamps + `atomic.Pointer` snapshot + `-config-check` printing sources. Subject: `feat(config): add clamped household policy over env defaults`. Check: `policy_test.go` covers every clamp and every default-on-error case; `-config-check` output for an unchanged `.env` byte-identical to today.

**P3 — consumers read policy.** `auth.go:85` TTL → `issueMemberSession`; `pinLimiter` reads `max/window/ipMax` from the snapshot instead of `auth.go:26-37` constants; `chat.go:136-139,197` model/TTS reads; `live.go` model at bridge start. Subject: `refactor(auth,httpapi): read TTL, PIN limits and models from policy`. Check: full `go test ./...`; existing rate-limit tests (`auth_test.go`) still pass with defaults; new test asserts a lowered limit takes effect without restart.

**P4 — admin identity.** `users.is_admin` / `admin_pin_hash` / `sessions.admin_elevated_at` in `AuthSession`, `validateSessionID`, `/api/admin/elevate`, `/lock`, and the two middlewares. Subject: `feat(auth): add admin capability with separate PIN and session elevation`. Check: `admin_test.go` authorization matrix; `session_test.go` unchanged and green.

**P5 — admin API.** Routes 3-22 from §5 + `internal/admin/confirm.go`. Subject: `feat(httpapi): add admin settings, users, credentials and audit routes`. Check: handler tests per route incl. 202-confirm flows; `routes_test.go` extended for 503-when-nil-auth and no-catch-all; `credentials_test.go` proves no read path.

**P6 — UI.** Drawer union, `[ admin ]` button, `AdminPanel` + nine subcomponents, `src/api/admin.ts`, `ConfirmationSheet` reuse. Subject: `feat(ui): add monochrome admin drawer`. Check: `bun run lint && bun run build`; manual pass at 1366×768 and tablet portrait; Escape/Tab behaviour identical to `ConfirmationSheet`; no colour introduced (review checklist item from `DESIGN.md` §12 "Theme creep").

**P7 — hardening + operator docs.** `docs/design/admin-console.md` gains an "operating it" appendix (how to set the first admin PIN, how to recover if it is lost — recovery is `sqlite3 /data/flo.sqlite "UPDATE users SET admin_pin_hash='' …"` then re-set, or re-bootstrap); `README.md` gets the one-paragraph admin section. Subject: `docs(admin): document first-admin setup and recovery`. Check: the recovery path is exercised once on a copy of a real DB.

**Verify on the LXC before trusting it** (in order):
1. `docker compose up -d --build` with the existing `.env`; `GET /healthz` returns ok.
2. Startup log prints `admin console locked: no admin PIN set`; `[ admin ]` is visible but `AdminGate` explains why.
3. Set the admin PIN through the console; confirm no PIN appears in `docker compose logs flo`.
4. Change `auth.pin_max_failures` to 3, then fail a PIN 3× → 429 `too_many_attempts`; reset to 5 and confirm it takes effect without restart.
5. Restart the container: env-owned values unchanged, DB-owned values survive, `-config-check` still redacts `FLO_DATA_KEY`/`GEMINI_API_KEY`.
6. `docker compose exec flo /app/flo -telemetry-report 1` still works (no rule change, `AGENTS.md` telemetry rule).
7. `sqlite3 /data/flo.sqlite "select action,target_id,outcome from admin_audit order by created_at desc limit 10"` shows the steps above; confirm no PIN or secret in `detail`.
8. Power-cycle: sessions still valid until TTL, elevation gone (expected).
9. Break `FLO_DATA_KEY` (wrong value) → process refuses to start (`config.go:130-145`) and no session is issued; restore.

---

## 9. What this plan deliberately does not do

- **No multi-tenancy.** One household, one DB, no org/tenant column anywhere.
- **No RBAC beyond admin/member/guest.** No permissions table, no scopes, no per-tool grants; `is_admin` is one boolean.
- **No settings import/export, no config file editing, no `.env` writes.** The process never rewrites its own environment; env changes remain an operator edit + restart.
- **No remote admin.** No admin API reachable from outside the Caddy-fronted `flo.home`, no tokens, no CLI-over-HTTP.
- **No backup button, no log tail, no chart.** The status block reports sizes and timestamps, not series; the nightly Proxmox backup of the LXC remains the restore path (`PROJECT-ROADMAP.md` Phase 9); "why did it fail at 21:04" is still answered by `docker compose logs`.
- **No metrics dashboards.** Usage stays `GET /api/telemetry/summary` + `-telemetry-report`; the audit log is a table, not charts (`DESIGN.md` §1 non-goals: no colourful dashboard).
- **No second factor, no password login, no OAuth admin.** Admin PIN + elevation only.
- **No adapter refactor.** Credentials CRUD provisions rows; the six adapters keep their global keys (`internal/tools/adapters/all.go:20-24`) until a separate phase makes `Resolver` their source.
- **No live-voice admin.** No admin tool is registered, so "Flo, add a user" is not a thing; the model cannot reach `/api/admin`.
- **No change to retention, telemetry rules, recognition, or the confirmation gate's TTLs.** The 15-day sweep and the `Enter`-must-not-confirm rule stay exactly as tested.

---

## 10. Operator decisions (recorded 2026-12-03)

These settle the `OPERATOR DECISION` items in §1(a)–(f) and the provisioning question in §5. Nothing above is rewritten; §2's precedence rule and the `Resolve()` contract stand as written.

- **Admin authentication: admin is a capability on exactly one user — the owner — with a separate admin PIN and a 10-minute elevation window.** `users.is_admin=1` only for `role='owner'`; `users.admin_pin_hash` is a different secret from the login PIN; `sessions.admin_elevated_at` gates writes. Rationale: the Surface Pro 4 is shared and the login PIN is typed in front of the household, so binding admin to the login PIN would let a watched login rewrite every PIN. Multi-admin, last-admin and self-demotion rules are therefore not required for v1 — but they stay enforced defensively (§4), because they cost nothing and prevent a later foot-gun.
- **Where settings live: DB > env > compiled default for runtime-editable keys**, with the shadowed env value shown and a per-key reset; restart-required and admin-forbidden keys stay env-owned. Rationale: the operator's last deliberate write wins, and editing `.env` requires a restart, so it is the *older* deliberate action; showing the shadowed env value removes the surprise.
- **PIN reset: an admin may reset any member's PIN without knowing the old one**, guarded by (i) the new PIN typed twice and never returned or logged, (ii) the target's sessions revoked in the same transaction, (iii) an `admin_audit` row. Rationale: a forgotten PIN otherwise bricks the account until someone hand-edits SQLite, which contradicts "easy to operate, back up, and explain".
- **Entry point: drawer panel**, `type Drawer = "none" | "chat" | "usage" | "admin"`, `[ admin ]` in the top bar; no router and no `#/admin` route. Rationale: the repo has no router and the drawer is the documented single slot, so a real route would add a second navigation model to a one-screen appliance.
- **Audit storage: a new `admin_audit` table**, surviving the 15-day retention sweep and user deletion, as in §3. Rationale: `tool_audit` is swept at 15 days and cascades on user delete, so it would lose the "who deleted whom" record exactly when it is needed.
- **Per-user settings: per-user artifacts only** — credentials, recognition templates, PIN/admin PIN, display name, role, sessions/devices, and the existing per-user PIN budget. No per-user model/TTS table for v1. Rationale: model and TTS selection are role-based in one place each, and a third precedence axis would turn every read site into a 3-level lookup.
- **First-build extras (2026-12-10): status block, trusted-proxy readout, music rescan with skip reasons, per-user history purge.** Each answers a question the household has already hit: how big the database has grown, why a PIN prompt locked out the whole household (a trusted-proxy mismatch), why an uploaded song is missing, and how to remove one member's history before the 15-day sweep. They are read-only or confirmed-destructive, so they add three admin reads, one elevated rescan and one confirmed purge — not a new surface.
- **`[ definições ]` is absorbed into the admin panel (2026-12-10).** The five `/api/settings/*` routes move under `/api/admin/*` and the drawer type loses `"settings"`. One elevation, one settings home, no second place where `FLO_CHAT_MODEL` can be written.
- **Credential CRUD scope: ship write-only provisioning in v1** — provider names listable, secrets settable/clearable, never readable — with an explicit UI caption that no adapter consumes stored credentials yet. Rationale: provisioning is useful immediately, while making `Resolver` the adapters' source is a separate phase (§9).
