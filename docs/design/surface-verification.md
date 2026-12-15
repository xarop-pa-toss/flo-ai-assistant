# Surface Pro 4 (Windows 10) verification checklist

Purpose: run the Phase 9 acceptance check (`flo.home` through the existing
Caddy) and a current-UI smoke test from the real Surface Pro 4. This is an
operator checklist, not a code change.

**Not in scope.** The Phase 6 wake-word spike cannot run yet: the repo has no
wake-word hook, no consent panel, and no detector (`internal/recognition`
contains only the hint contract). Do not attempt steps 6–14 of
`phase6-recognition-spike.md` until that phase is unblocked.

Record every result in §6. A check with no recorded evidence is not passed.

---

## 1. Preconditions on the Flo LXC (not on the Surface)

1. `.env` has:
   - `FLO_BIND_IP=<LXC LAN IP>` — currently `0.0.0.0`
   - `FLO_SECURE_COOKIES=true` — currently `false`; required because TLS ends at
     Caddy
   - `FLO_DATA_KEY` set to the key that owns the existing `/data` rows
2. `docker compose up --build -d`
3. `curl -fsS http://127.0.0.1:3000/healthz` → `{"status":"ok"}`.
   A `503 {"status":"degraded",...}` means the session store did not open.
4. The existing Caddy proxies `flo.home` to `<FLO_BIND_IP>:3000` (no second
   Caddy, no app-owned TLS).
5. Decide the build under test. `HEAD` is commit `583964d`; the working tree has
   uncommitted Phase 13 files (OpenCode provider, settings drawer, provider
   tests). If the Surface must exercise the settings drawer, commit that work and
   rebuild first; otherwise record the commit actually deployed.

---

## 2. One-time Surface setup

1. **Network.** Same LAN as Caddy, or bring up WireGuard. Verify with
   `ping <caddy-ip>`.
2. **Name resolution.** Open `https://flo.home/healthz`. If the name does not
   resolve, add one line to `C:\Windows\System32\drivers\etc\hosts`
   (Notepad → Run as administrator):
   ```
   <caddy-ip>  flo.home
   ```
3. **Trust Caddy's local CA.** `getUserMedia` refuses to run in a context with a
   certificate error, so this is a hard gate, not cosmetic.
   - Copy `/data/caddy/pki/authorities/local/root.crt` out of the Caddy
     container to the Surface.
   - Double-click → **Install Certificate** → **Local Machine** → **Place all
     certificates in the following store** → **Trusted Root Certification
     Authorities** → Finish.
   - Alternative in an elevated PowerShell:
     ```powershell
     Import-Certificate -FilePath .\root.crt -CertStoreLocation Cert:\LocalMachine\Root
     ```
   - Confirm with `certutil -store Root | findstr /i caddy`, then restart Edge.
4. **Microphone permission.**
   - Windows Settings → Privacy & security → Microphone → **Allow desktop apps
     to access your microphone** on.
   - Accept the per-site prompt in Edge on first use.
   - Windows Hello is not an authorization path for Flo; do not look for it here.
5. **Display/power (for a later spike, harmless now):** keep the Surface on
   mains power, and note whether Edge discards the tab after the display sleeps.

---

## 3. Phase 9 acceptance checks

| # | Check | Expected | Record |
|---|-------|----------|--------|
| 9.1 | `https://flo.home/healthz` | clean padlock, HTTP 200, `{"status":"ok"}` | |
| 9.2 | `https://flo.home/` | Go-served build (no Vite overlay/HMR), avatar visible, idle caption `Toca no microfone para falar` | |
| 9.3 | DevTools → Network → reload | no requests to `:5173`, no `@vite/client` in the page source | |
| 9.4 | PIN login with `FLO_BOOTSTRAP_OWNER_PIN` | lock screen accepts, session starts, reload keeps it | |
| 9.5 | Guest entry | `convidado` session starts; no history; guest tools limited | |
| 9.6 | Wrong PIN ×5 | typed error, then `429` lockout — not a crash | |
| 9.7 | `docker compose restart flo` after login | session survives (SQLite), `/healthz` green after restart | |
| 9.8 | Recreate the container | `/data/flo.sqlite` retains users/settings/history | |

If 9.1 fails, stop: everything after it depends on a trusted secure context.

---

## 4. UI and behavior smoke test

1. **Typed turn.** Open the chat drawer, send `Olá, Flo. Diz-me o que consegues
   fazer.` Expect a Portuguese reply, `requestId`/model visible in the detail
   area, no mixed-language answer.
2. **English turn.** Send `What can you do?` Expect an English reply, proving
   language mirroring.
3. **Voice turn.** Tap the avatar or **Listen**, grant the mic, speak one short
   question, stop. Expect `A ligar…` → `A ouvir` → transcript → spoken reply and
   moving avatar frames. Verify the socket in DevTools → WS: audio only after the
   auth frame, clean close on stop.
4. **Tool call.** `Adiciona leite à minha lista de tarefas.` Expect a
   `todo.add` result with a spoken summary and readable detail; no confirmation
   for a harmless write.
5. **Music.** Ask Flo to play music, or use the music drawer. Expect the
   station or remote track to play in the browser, a 25 % default gain, and the
   "current X %, use 25 %?" prompt only when a stored gain is above the default.
   Confirm no stream URL appears in `/api/music/sources`.
6. **Usage drawer.** `[ usage ]` opens, shows local aggregates, no external
   network request. As guest, it returns `403 guest_forbidden`.
7. **Failure surfaces.** Temporarily stop the network or use a bad tool input;
   expect a spoken failure line plus a readable code/message, not a silent
   spinner.
8. **Settings drawer (only if Phase 13 is deployed).** Owner only, behind the
   PIN elevation window: set/clear the OpenCode key, confirm the key is never
   echoed, switch model, and read allowance/spend. A guest or unelevated owner
   must get `elevation_required`.
9. **Reload/resume.** Close Edge, reopen `https://flo.home/`, confirm the session
   and the last conversation are still there (within the 15-day window).

---

## 5. Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `ERR_CERT_AUTHORITY_INVALID` | Caddy root CA not trusted in **Local Machine → Trusted Root** | Reinstall the CA for the machine store, restart Edge |
| Edge searches the web for `flo.home` | name resolution failed | Add the `hosts` entry, or use `https://flo.home./` with a trailing dot |
| `502`/`503` from Caddy | `FLO_BIND_IP` still `0.0.0.0` or wrong LXC IP; container down | Fix `.env`, `docker compose up -d`, `curl /healthz` on the LXC |
| Mic prompt never appears | Windows privacy blocks desktop apps | Enable desktop-app mic access, reload the page |
| Login appears to succeed then `/live` closes | `FLO_SECURE_COOKIES=false` behind TLS | Set `true`, restart, re-login |
| Settings drawer shows `elevation_required` | 10-minute elevation window lapsed | Re-enter the owner PIN in the drawer |

---

## 6. Result record

Fill after the run; keep secrets out of this file.

```
Date:
Surface: Windows 10 build (winver):
Edge version (edge://version):
Deployed commit:
LXC IP / FLO_BIND_IP:
FLO_SECURE_COOKIES:
Caddy root CA trusted: yes / no
9.1 healthz:            pass / fail  (status code)
9.2 Go build served:    pass / fail
9.3 no Vite assets:     pass / fail
9.4 PIN login:          pass / fail
9.5 guest:              pass / fail
9.6 lockout:            pass / fail
9.7 restart survives:   pass / fail
9.8 volume persists:    pass / fail
Typed pt-PT turn:       pass / fail
English mirror:         pass / fail
Voice turn:             pass / fail
Tool call:              pass / fail
Music + gain:           pass / fail
Usage drawer:           pass / fail
Failure surfaces:       pass / fail
Settings drawer:        pass / fail / not deployed
Reload/resume:          pass / fail
Notes / blockers:
```

Phase 9 is DONE only when 9.1–9.8 and the core UI checks are recorded here (or
in `PROJECT-ROADMAP.md`) with this device and the deployed commit.
