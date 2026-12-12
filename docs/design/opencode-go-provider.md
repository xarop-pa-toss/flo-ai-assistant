# OpenCode Go provider and the model settings panel

Status: implemented (Phase 13, 2026-12-08); this page stays the contract, so re-probe it before changing the wire format. Voice, TTS, grounded search, maps and images stay on Gemini; only the text chat path (including the tool loop) moves to OpenCode Go.

## Why

The operator holds an OpenCode Go subscription and wants Flo's text model to run on it, with a settings surface to pick the model and see allowance/spend. Go models change often (deprecations, new ids), so a vanished model must degrade into a fallback instead of a failed turn.

## Verified provider contract (probed 2026-12-08 with the operator's `oc_sk_` key)

- Base URL for the Go plan: `https://opencode.ai/inference/go`. Pay-as-you-go uses `https://opencode.ai/inference`.
- Chat: `POST {base}/openai/v1/chat/completions`, OpenAI-compatible. Auth `Authorization: Bearer oc_sk_...`.
- **`x-opencode-session` header is mandatory** (missing → `400 {"type":"error","error":{"type":"MissingSessionID",...}}`). Use one stable id per Flo conversation.
- Tool calling works: reply carries `choices[0].message.tool_calls[{id,type:"function",function:{name,arguments}}]` with `content: null`; tool results go back as `{"role":"tool","tool_call_id":...,"content":"..."}`.
- Usage comes back on every completion:
  `usage.opencode = {billing_source:"go", list_cost, allowance, tokens:{input,output,reasoning,cache_read,cache_write_5m,cache_write_1h}}`;
  `usage.cost` is `0` on Go because the subscription covers it and `allowance` is the consumed part of the plan allowance.
- Unknown/removed model: `400 {"error":{"type":"server_error","message":"Model <id> isn't included in OpenCode Go. ..."}}` — there is no dedicated error type, so classification must match that message and the catalog.
- Catalog (public, key optional): `GET {base}/v1/models` returns 36 entries, 30 `type:"chat"`, each with
  `limit{context,output}`, `cost{...}`, `go{monthly_usage:{go:15,"go-plus":60,"go-teams":20}, training, zdr, limited_regions, featured}`, `capabilities{tools.supported, reasoning…}`.
- Workspace catalog: `GET https://opencode.ai/console/api/v1/models` (key required) keyed by provider id; `opencode-go` is present on this subscription.
- Usage export: `GET https://opencode.ai/console/api/v2/usage/export?range=7d|30d|90d` → CSV
  `day,user_type,user_id,user_name,provider,model,requests,input_tokens,output_tokens,cache_read_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cost_micro_cents,cost_usd`.
- Allowance windows: 5-hour = 20% of the monthly allowance (window starts at first use of that allowance), weekly = 50% (resets Monday 00:00 UTC), monthly resets at the start of the paid period. No headers report them; Flo computes them from `allowance` per turn and cross-checks with the CSV.
- **Allowance math (measured, three models, constant):** the plan's monthly allowance is a fixed pool of allowance units (`A = 60` on the operator's Go plan). A request consumes `allowance = list_cost × A / monthly_usage.go(model)`; equivalently the share of the monthly allowance is
  `pct = list_cost / monthly_usage(plan, model)` — because `allowance/A = list_cost·A_go/mu_go / (A_go·mu_plan/mu_go) = list_cost/mu_plan`. Measured: haiku list 3.8e-6 → allowance 1.52e-5 (k=4.0, mu.go=15 → A=60), glm-5.3-flash k=1.0 (mu.go=60 → A=60), deepseek-v4.1-flash k=0.6 (mu.go=100 → A=60). Free models report `allowance: 0`. So the panel must convert CSV `cost_usd` (list price) per model with `cost_usd / monthly_usage(plan, model)`, never compare list cost to the plan price ($10) directly.
- A `403 error code: 1010` (Cloudflare) is returned for a `Python-urllib` User-Agent; `curl`, `Go-http-client`, `Mozilla/5.0` and custom ids all pass. Flo sets an explicit `User-Agent: flo/<version>` and must never inherit a blocked default.
- No realtime/audio/TTS models exist on Go (only `chat`, `decision`, `embedding`), which is why voice stays on Gemini.

## Architecture

### 1. `internal/opencode` — provider client

```go
type Client struct { /* http.Client, baseURL, key func() (string, error), now func() time.Time */ }
func New(cfg Config) *Client
type Config struct { BaseURL, APIKey string; HTTPClient *http.Client; UserAgent string }

type Message struct { Role, Content string; ToolCallID string; ToolCalls []ToolCall }
type ToolCall struct { ID, Name, Arguments string } // arguments is the raw JSON string
type ToolSpec struct { Name, Description string; Parameters json.RawMessage }

type Completion struct { Text string; Calls []ToolCall; Usage Usage; Model string }
type Usage struct { Input, Output, Total, CacheRead int; ListCost, Allowance float64 }

func (c *Client) Complete(ctx context.Context, req Request) (Completion, error) // Request: Model, SessionID, Messages, Tools, System, MaxTokens, Temperature
func (c *Client) Models(ctx context.Context) ([]Model, error)                  // GET {base}/v1/models
func (c *Client) UsageExport(ctx context.Context, days int) ([]UsageRow, error) // CSV, days ∈ {7,30,90}
func ClassifyError(err error) (code string, retryable bool)                    // model_unavailable | rate_limited | quota_exceeded | upstream_error | unauthorized | timeout
```

Errors carry the HTTP status and raw body so `ClassifyError` can recognise the Go `"isn't included"` message. `Model` mirrors the catalog fields the panel needs (`ID, Name, Family, ContextLimit, OutputLimit, MonthlyUsage map[string]float64, Featured bool, ToolsSupported bool`).

### 2. Provider-neutral tool loop (`internal/llm`)

Move the loop currently in `internal/httpapi/chat_tools.go` behind:

```go
type Provider interface {
    Complete(ctx context.Context, req Request) (Reply, error) // same shapes as opencode, provider-agnostic
}
```
- `llm.GeminiProvider` wraps `gemini.FunctionCaller` and keeps today's behaviour byte-for-byte (including `repairToolReply`).
- `llm.OpenCodeProvider` wraps `opencode.Client`; its repair step re-asks without tools.
- `runToolChat` keeps its current signature shape but takes `llm.Provider` plus `[]llm.ToolSpec` (from `Registry.ToolSpecs(actor)`, built from the existing `spec.Schema`).
- `Registry.Declarations` stays for the Live/Gemini path; `Registry.ToolSpecs` is the new neutral accessor.

### 3. Settings storage (`app_settings`, as planned in `docs/design/admin-console.md:140-166`)

```sql
CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY, value TEXT NOT NULL, dtype TEXT NOT NULL DEFAULT 'string',
  updated_by TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT ''
);
```
Keys: `ai.provider` (`opencode`|`gemini`, default from `FLO_AI_PROVIDER`), `opencode.model.chat`, `opencode.model.guest`, `opencode.plan` (`go`|`go-plus`|`go-teams`, default `go`), `opencode.fallback` (comma list), `opencode.api_key` (AES-GCM blob base64 using `FLO_DATA_KEY`), `opencode.catalog` (JSON), `opencode.catalog_at` (RFC3339), `opencode.usage` (JSON cache), `opencode.usage_at`, and the Gemini side `gemini.model.chat`, `gemini.model.guest`, `gemini.model.live`, `gemini.model.guest_live`, `gemini.model.search`, `gemini.model.image`, `gemini.model.tts` (see §4a).
Absence of a row means "use env/default", so reset is `DELETE` (`store.Settings` gains `GetAppSetting/SetAppSetting/DeleteAppSetting`).

### 4. Resolution and graceful degradation

`internal/provider.Resolver` resolves per turn: provider + model for `chat`/`guest`.
- Selected model missing from the fresh catalog → try the configured fallback list in order, then `FLO_OPENCODE_FALLBACK_MODEL` (env), then the catalog's `featured` cheapest tool-capable model.
- Completion error classified `model_unavailable` → mark the selection stale, retry once with the resolved fallback, and return the reply plus `modelFallback` metadata.
- `rate_limited`/`quota_exceeded` → HTTP 429/503 with code preserved; `unauthorized` → 503 `provider_unauthorized` naming the settings panel.
- Catalog fetch failure → cached catalog; no cache → env defaults still work.
- Every automatic switch records a telemetry event `provider.fallback` and appears in `GET /api/settings/provider` as `fallback:{active,from,to,reason}`.

### 4a. One model per function

`GET /api/admin/provider` now carries three more fields, and the drawer shows a row per function:

| Function id | Row key | Default |
|---|---|---|
| `chat` | `opencode.model.chat` or `gemini.model.chat` (follows `function.provider.chat`, else `ai.provider`) | `FLO_CHAT_MODEL` |
| `guest` | `opencode.model.guest` or `gemini.model.guest` (follows `function.provider.guest`, else `ai.provider`) | `FLO_GUEST_MODEL` |
| `live` | `gemini.model.live` | `FLO_LIVE_MODEL` |
| `guest_live` | `gemini.model.guest_live` | `FLO_GUEST_LIVE_MODEL` |
| `search` (web + maps) | `gemini.model.search` | `FLO_SEARCH_MODEL` |
| `image` | `gemini.model.image` | `FLO_IMAGE_MODEL` |
| `tts` | `gemini.model.tts` | `FLO_TTS_MODEL` |

The chat and guest rows are the only ones both providers can serve, so each carries its own provider pin: `function.provider.chat` and `function.provider.guest` hold `opencode` or `gemini`, and an absent row falls back to `ai.provider`. Pinning one row leaves the other alone — the household can run on OpenCode Go while guests stay on Gemini. `PATCH /api/admin/provider` accepts `{"functionProviders": {"guest": "gemini"}}`, and unpinning is the empty string. Pinning any other row is 400 `invalid_setting`: OpenCode Go serves no voice, grounding, image or speech model, so the drawer must not promise one.

Each row writes into its own provider's pair, so flipping a pin or the global default never overwrites the other side's choice. Every other row is Gemini-only — voice, grounding, maps, images and TTS have no OpenCode equivalent — and is stored under its own `gemini.model.*` key. `PATCH /api/admin/provider` accepts `{"functions": {"live": "gemini-3.8-live", "tts": ""}}`; an empty string deletes the row back to the environment default, an unknown function id is 400 `invalid_setting`, and an id that is not in the live catalog is 400 `unknown_model`.

The Gemini options come from `client.Models.List` (`internal/gemini/models.go`), cached for an hour per settings instance and exposed as `geminiModels: [{id, name}]`. A failed fetch leaves the list empty and reports `geminiCatalogError` with the upstream message, so the drawer can say why it is empty instead of silently showing nothing. Overrides are read per turn (`FunctionModel`), which is also how `search`/`maps`/`images` pick their model (`tools.WithModelFunc`) without rebuilding the tool registry.

### 5. HTTP surface (all owner-only, elevated)

Paths below were renamed from `/api/settings/*` to `/api/admin/*` with the admin console (`docs/design/admin-console.md`); the bodies and semantics are unchanged.

`RequireOwner()` (role==owner) then `RequireElevation()` (session column `sessions.admin_elevated_at` within `FLO_ADMIN_ELEVATION_TTL`, default 15m). Elevation is granted by `POST /api/settings/elevate {"pin": "..."}` verifying the owner PIN hash; wrong PIN uses its own limiter bucket `"elevate:"+userID`.

| Method | Path | Body / Result |
|---|---|---|
| POST | `/api/settings/elevate` | `{pin}` → `{elevatedUntil}`; 401 `invalid_pin` |
| GET | `/api/settings/provider` | `{provider,keyConfigured,plan,plans,selected:{chat,guest},fallback:[ids],models:[...],fallbackState}` |
| PUT | `/api/settings/provider/key` | `{key}` → `{keyConfigured:true}`; never echoes the key |
| PATCH | `/api/settings/provider` | `{provider?,modelChat?,modelGuest?,plan?,fallback?}` → same shape as GET |
| GET | `/api/settings/usage` | `{asOf,plan,monthlyUsd,spent:{month,week,fiveHour},windows:{fiveHour:{used,limit},week:{used,limit},month:{used,limit}},rows:[{day,model,requests,input,output,cacheRead,costUsd}],totals}` where `used`/`limit` are **percent of the monthly allowance** (0-100) computed as `cost_usd / monthly_usage(plan,model)` summed over rows, and limits are 20/50/100 |

`modelChat`/`modelGuest` are validated against the fresh catalog (chat type, tools supported for chat); an unknown id → 400 `unknown_model`.

### 6. Frontend

`Drawer` gains `"settings"`; top-bar `[ settings ]` button only for `role === "owner"`. `SettingsPanel.tsx` follows the `TelemetryPanel` shell (right drawer, monochrome, mono tables) with two tabs: `[ modelos ]` (provider, plan, per-audience and per-function models, key, fallback chain, and the spend gauges/table) and `[ música ]`.
- Modelo: provider radio (OpenCode Go / Gemini), plan select, model select for household and guests with monthly allowance and context, key field (write-only), fallback list hint, "desbloquear" PIN step, stale/fallback banner.
- Utilização: three gauges (5 h / semana / mês) with used-of-limit, spend table by day/model for 30 days, last refresh + refresh button.
Strings go in `src/ui/strings.ts` (pt-PT), errors mapped like `extractChatError`.

## Out of scope

MCP servers, per-user provider keys, streaming, realtime voice on Go, moving search/maps/images, and the full admin console (users, sessions, audit) planned in `docs/design/admin-console.md`.

## Test plan

- `internal/opencode`: httptest server asserting the session header, tool round trip, `isn't included` classification, CSV parsing, catalog parsing, missing key → unauthorized.
- `internal/llm`: a fake provider reproducing Gemini's content semantics to prove `runToolChat` behaviour is unchanged; opencode loop tests for confirmation stop and round budget.
- `internal/provider`: fallback selection order, stale detection, catalog-cache fallback.
- `internal/httpapi`: owner/member/guest matrix (403 codes), elevation TTL expiry, PATCH validation, usage aggregation math from a fixed CSV.
- Frontend: `bun run lint` + `bun run build`; panel rendering has no test harness yet (documented gap).
