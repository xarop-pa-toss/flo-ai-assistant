# Phase 6 — Recognition spike protocol and consent contract

Status: design only, and READY to run. The operator unblocked the phase on
2026-12-09: the Surface Pro 4 (Windows 10) plus the operator's own Android phone
are the measured fleet — the second phone is no longer required, so the protocol
runs two-handed and the wife's phone joins later if the numbers warrant it.
Nothing in this document is implemented today: `internal/recognition/recognition.go`
contains only the hint contract, and the repo has no wake-word hook and no
consent panel component.

Companion sources: `docs/design/DESIGN.md` §5 (contracts), §6.1 (voice session),
§9 (invariants); `docs/design/requirements.md` R-04, R-05, R-18, R-19, R-23;
`PROJECT-ROADMAP.md` Phase 6.

## 1. Purpose and non-goals

**Purpose.** Decide, from measurements on the three real target devices, whether
a local in-browser wake word is shippable for this household. The spike answers
one question: *does hands-free addressing work reliably enough on the Surface
Pro 4 that the household would use it instead of tapping the mic, and does
push-to-talk on the Android phone hold up in the same room?*

This is feasibility evidence. It ships no wake-word code and changes no
`src/**` or `internal/**` file.

**Non-goals (do not build these, regardless of spike outcome).**

- No cloud wake-word service and no audio upload for detection. The detector runs
  in the page; the gate stays closed until it fires.
- No continuous ambient recognition (no always-scoring speaker identification in
  the background).
- No always-on microphone. The mic opens only for an explicit listen or an
  already-running session, and the indicator (section 6) is always visible while
  it is open.
- No server-side biometric storage until the consent UI of section 6 exists.
  Enrollment is blocked on that UI, not on the spike.
- No second detector, no new dependency, no WASM model bundled during this
  phase. Candidate evaluation is decision branch (c) and needs a fresh operator
  decision.
- No `flo.home` routing changes, no second Caddy, no app-owned TLS.

## 2. Hardware matrix

Record one row per device before any attempt. Fill every field; "not offered" is
a valid, informative value. The measured fleet is two devices: the Surface
Pro 4 running Windows 10 (mains power, stationary near the main room) and the
operator's Android phone. There is no Android tablet in this household, and the
second phone is optional.

| Field | How to read it | Surface Pro 4 (Windows 10) | Android phone |
|---|---|---|---|
| OS build | Windows: `winver`. Android: Settings → About phone → Build number | | |
| Browser + version | `edge://version` / `chrome://version` | | |
| Mic device | Windows: Settings → System → Sound → Input. Android: Settings → Sound → Microphone | | |
| Mic granted sample rate | Browser console: `(await navigator.mediaDevices.getUserMedia({audio:true})).getAudioTracks()[0].getSettings().sampleRate` | | |
| `AudioContext.sampleRate` | Browser console: `new AudioContext().sampleRate` | | |
| Requested vs actual capture rate | App requests 16000 (`src/App.tsx:580-588`, `src/App.tsx:593`); browsers may return another rate and resample. Record `getSettings().sampleRate` and the context rate. | | |
| Measured input latency | Section 3 step 9 (slow-motion frame count) | | |
| Survives screen-off | Section 3 step 10: 10 minutes screen off (Surface: display off, machine awake), then 5 wake attempts. Phones: not applicable, see step 10. | | |
| Install state | Current repo has no `manifest.webmanifest` and no service worker (`index.html`, `public/` contain neither), so the browser offers only a shortcut, not an installed PWA. Record which was used: browser tab, or home-screen shortcut (Android "Add to Home Screen"; Windows "Install this site as an app" / "Create shortcut"). | | |
| 30-minute soak: CPU / battery | Section 3 step 11. The Surface is on mains power, so record Task Manager CPU and display state instead of a battery delta; the phones record battery before/after and Android Settings → Battery → Chrome. | | |
| Thermal / throttle note | Any "device is warm" or frame-drop observation during the soak | | |

Permission notes, one per device — these are the only device-level grants the
spike depends on. Flo requests no camera track (`src/App.tsx:841` asks for
`audio` only), so a camera prompt is a finding to record, not a grant to rely on:

- **Surface Pro 4.** Grant the microphone in the browser prompt, and confirm
  Windows Settings → Privacy → Microphone allows desktop apps, or the browser
  sees a device and captures nothing. Expect no camera prompt.
- **Android phone.** Grant the microphone for `https://flo.home`
  in Chrome's site settings, and confirm Android Settings → Apps → Chrome →
  Permissions → Microphone. Record whether the prompt granted "while using the
  app" or "only this time" — the latter lapses and breaks a later step. Expect
  no camera prompt.

The install-state row is a finding, not a gap to paper over: a real PWA install
needs a manifest and service worker, which this phase does not add. If wake word
later depends on screen-off survival, that dependency is recorded here first.

### Windows Hello is not a web authorization path

Windows Hello is an OS-level unlock and WebAuthn authenticator mechanism: it
unlocks the Windows session and signs a challenge for a site that has registered
a credential, but it does not tell a web page who is sitting at the keyboard.
The browser exposes no Hello shortcut to the page, no page can ask "who is
this?" and receive a person, and Flo has no WebAuthn credential flow and
enrolls nothing with the platform authenticator. Flo's identity model is a
Flo-local PIN over a device-bound session (`internal/auth/session.go`,
`docs/design/DESIGN.md` §5), and a Hello unlock changes neither the session nor
`AuthorizedAt`. Camera and microphone permissions granted through the browser's
own prompt are therefore the only device-level grants this spike depends on.
Attaching Hello, or any other hardware-backed login, to identity would be a
separate, explicitly scoped phase with its own threat model, not something this
spike tests.

## 3. Spike protocol (runnable by the operator)

Pre-flight must pass before any measurement; a failure here invalidates the run.

1. **Deploy over HTTPS.** On the Flo LXC: `docker compose up --build -d`, then
   `curl -fsS http://127.0.0.1:3000/healthz`. Set `FLO_SECURE_COOKIES=true` in
   `.env`, since TLS terminates at Caddy (`.env.example`). The existing Caddy
   must proxy `flo.home` to `${FLO_BIND_IP}:3000` (`compose.yaml` header comment).
2. **Confirm the secure context on each device.** Open `https://flo.home/healthz`.
   A certificate warning is a hard stop: `getUserMedia` requires a trusted secure
   context. Install the Caddy root CA on the device, reload, and re-check for a
   clean padlock. Record the outcome in the matrix.
3. **Confirm the app is the real build**, not the Vite dev server: the page is
   served by the Go binary, and the caption under the avatar reads
   `Tap microphone to talk` (`src/components/AvatarStage.tsx:187`).
4. **Grant the mic once.** Tap the avatar (`src/components/AvatarStage.tsx:202`)
   or **Listen**, accept the permission prompt, confirm the caption becomes
   `Listening` and that stopping returns it to `Tap microphone to talk`
   (`src/components/AvatarStage.tsx:186-187`). This proves capture, socket, and
   teardown work before timing anything.
5. **Measure the floor.** With the room quiet, record in the log: the granted
   sample rate, `AudioContext.sampleRate`, and the browser console
   `performance.now()` delta across 10 taps of the mic button (tap → caption
   `Connecting...`). This is the tap baseline the wake gate is compared against;
   it is not a pass criterion.
6. **Wake attempts — 30 per device.** The Surface Pro 4 is the stationary
   hands-free candidate, so it stays on mains power at the marked distances and
   takes the full protocol: 10 attempts at 1 m facing the device, 10 at 2 m at
   45° off-axis, 10 at 3 m with your back turned. The phone takes the same
   30 attempts propped upright on a stand at the same distances, recorded as
   diagnostic only — their realistic mode is push-to-talk in the hand (step
   12), so their numbers fill the matrix without selecting a branch. Normal
   household volume, one accepted wake phrase spoken once (`Olá Flo` primary,
   `Hey Flo` fallback), 10 s between attempts.
   Count an attempt as a **detection** only if the avatar leaves its idle frame
   and the caption changes without a tap, within 3 s of the phrase ending.
   Otherwise record a miss and tap the mic so the next attempt starts clean.
7. **Ambient false-positive sessions — 10 × 5 minutes per device.** Ordinary
   room noise only: talking between household members (not at the device),
   kitchen sounds, footsteps, a door. No TV, no music. Start a 5-minute timer
   with the mic open and the gate closed; log every unrequested reaction with
   its timestamp. Do not speak the wake phrase in these sessions. The 50-minute
   criterion is evaluated on the Surface Pro 4's ten sessions; the phones' ten
   sessions each are reported separately as diagnostics.
8. **Media sessions — 5 × 5 minutes per device.** TV dialogue at normal volume
   for 3 sessions, music with vocals for 2. Same logging as step 7. These are
   diagnostic: they show how far the detector is from media robustness and are
   reported separately, not averaged into the ambient criterion.
9. **Latency, measured not felt.** Record each successful detection with a
   slow-motion camera at 240 fps (either phone, filming the device under test)
   or a 60 fps screen recording on another device. Frame-count from the last
   frame containing voiced energy to the first frame where the avatar's frame or
   caption changes. 240 fps → 4.17 ms per frame; 60 fps → 16.7 ms per frame.
   Note the frame rate and the arithmetic in the log.
10. **Screen-off survival.** Surface Pro 4: with the display set to turn off
    after 1 minute and the machine held awake on mains power, leave the mic open
    and the gate closed for 10 minutes with the display off, then wake the
    display and speak the phrase 5 times. Record how many were detected without
    a tap, and whether the browser suspended capture (caption stale, or the page
    reloaded on wake). Phones: a locked screen ends the browser session and with
    it push-to-talk, so this criterion does not apply; record
    `n/a — PTT while held` and measure the replacement instead — 10 minutes
    screen off, then wake the device and complete one held push-to-talk turn
    without re-granting permission or reloading the page.
11. **30-minute soak.** Leave the mic open with the gate closed for 30 minutes.
    Surface Pro 4: on mains power, so record Task Manager CPU, whether the
    display slept, whether the tab was discarded or reloaded, and any thermal
    note; a battery delta is not recorded because the device is not on battery.
    Phones: on a full charge, record battery percentage before/after, CPU as
    reported by Android Settings → Battery → Chrome, whether the tab was
    discarded or reloaded, and any thermal note.
12. **Push-to-talk fallback.** Stop the session, confirm the mic indicator is off,
    tap the avatar, speak, and confirm the normal voice turn works. Repeat after a
    page reload with the permission already granted. On the phone this is the
    primary mode, so run it while holding the device, screen on, at arm's length.
    This is the behaviour the household keeps if the wake word loses.
13. **Privacy check (hard gate).** With DevTools open on the device
    (Android: `chrome://inspect` from the Surface; Surface: F12), Network → WS, leave
    the gate closed for 2 minutes and speak ordinary sentences. There must be no
    `/live` connection and no request carrying audio. `usage_events` must gain no
    row for that period (`go run ./cmd/flo -telemetry-report 1`). Any audio frame
    before the gate opens fails the spike outright — see section 5.
14. **Record the result.** Fill the result template in section 9 below: one
    row per device, the measured criteria, and the branch. Raw attempt logs stay
    local (section 4) and are never committed.

Fixed pass criteria (no operator discretion):

| Criterion | Threshold |
|---|---|
| Wake detections | ≥ 27 / 30 (gating on the Surface Pro 4; phones diagnostic) |
| Ambient false positives | ≤ 1 per 5 minutes (≤ 10 across the 50 ambient minutes; gating on the Surface Pro 4) |
| Phrase end → avatar reaction | ≤ 300 ms at p95 of the detected attempts |
| Pre-gate audio egress | 0 frames, 0 requests, 0 telemetry rows |

p95 is computed over the detected attempts: sort ascending, take index
`ceil(0.95 × n) − 1`. With 27 detections that is the 26th value.

Thresholds are unchanged; applicability is per device. The Surface Pro 4 is the
hands-free candidate, so the wake, ambient, and latency criteria gate the branch
there. Both phones are measured with the same protocol, but their realistic mode
is push-to-talk while held (step 12), so a phone FAIL on those criteria is
recorded as a diagnostic and does not force branch (b); what replaces it as the
phone's gating criterion is one held push-to-talk turn after a page reload with
the mic permission already granted (step 12).

## 4. What to measure and how

One CSV row per attempt or per false positive, written by hand or by the
operator's own local script — there is no repo script for this. Store logs
outside the repository, e.g. `~/flo-spike/<device>-<yyyy-mm-dd>.csv`. They are
never committed and never leave the operator's machine; only the aggregate
summary appended to section 9 of this document is committed.

Columns (exact, in this order):

| Column | Value |
|---|---|
| `ts` | ISO 8601 local time, second precision |
| `device` | `surface-pro-4`, `android-phone-a`, or `android-phone-b` |
| `phase` | `wake`, `ambient`, `media`, `screen-off`, `soak` |
| `attempt` | 1–30 for `wake`, 1–5 for `screen-off`, empty otherwise |
| `distance_m` | 1, 2, or 3; empty for non-wake phases |
| `orientation` | `facing`, `off-axis-45`, `back-turned`; empty otherwise |
| `detected` | `1` / `0` |
| `latency_ms` | measured value, empty when `detected=0` |
| `latency_method` | `240fps-slowmo`, `60fps-screenrec`, or empty |
| `false_positive` | `1` for an unrequested reaction, else `0` |
| `noise_class` | `quiet`, `household`, `tv`, `music` |
| `note` | one short free-text line, no audio, no transcript content |

Rules: no raw audio, no recordings of household speech, no biometric samples in
the log. The log is evidence about the detector, not about the people.

## 5. Decision gates

Evaluate the Surface Pro 4 against the section 3 criteria, then apply the
worst-device rule. The phone is classified the same way and its numbers
are recorded in section 9, but a phone result never selects the branch: they are
push-to-talk devices by design (section 8), and their gating measurement is the
held push-to-talk turn. One branch, no per-device split for the wake word (a
split doubles the support surface for one household and is not worth it).

Device classification:

- **PASS** — detections ≥ 27/30, ambient FPs ≤ 10 total over the 50 ambient
  minutes, p95 ≤ 300 ms.
- **FAIL** — detections ≤ 23/30, or ambient FPs ≥ 16 total, or p95 > 500 ms.
- **BORDERLINE** — anything else (24–26/30, 11–15 total ambient FPs, 301–500 ms
  p95). Total counts, not session averages: one bad session is one bad session.

Override: any pre-gate audio egress (step 13) forces branch (b) regardless of
scores. A detector that streams before the gate cannot satisfy the consent
contract, so it is not shippable at any accuracy.

| Worst device | Branch | What happens next |
|---|---|---|
| Surface Pro 4 PASS | (a) | Ship browser-only wake word behind an explicit per-user enroll toggle, hands-free on the Surface only. PTT stays, and remains the only mode on the phone. |
| Surface Pro 4 BORDERLINE, no FAIL | (c) | Do not ship. Revisit with a different local detector before writing feature code; the current one is marginal on real hardware. |
| Any Surface Pro 4 FAIL | (b) | Push-to-talk only; drop the wake word. Remove it from Phase 6 scope and note the result in `PROJECT-ROADMAP.md`. |

Branch (a) consequences to record, not re-decide: the enroll toggle defaults off;
the mic-open indicator is mandatory; the Surface tab must be in the foreground or
documented as screen-on only (step 10 decides which); wake phrase detection never
opens a private session by itself.

Branch (c) is not "try harder with the same detector". It reopens only the
detector choice, behind a new operator decision; no WASM model or dependency is
added until then.

Branch (b) is a success, not a failure: push-to-talk already works
(`src/App.tsx:566-618`) and is the recorded fallback in D-019.

## 6. Consent UI contract (design only, no code)

Constraints: white canvas, black pen-and-ink, small mono captions
(`font-mono text-xs tracking-wide text-neutral-500`,
`src/components/AvatarStage.tsx:243`). No color, no new theme. Enrollment is
reachable only inside an authorized session, because enrolling a voice is a
private act; the template belongs to the signed-in user, and only that user may
enroll or delete it.

Screens and affordances:

1. **`[ voice ]` row** — one mono caption row in the existing drawer idiom, shown
   only to a signed-in member. Guests never see it. Tapping opens the voice
   panel; it does not start the mic.
2. **Enroll panel** — heading `enroll voice`, mono body text stating exactly:
   three phrases are captured (≈ 12 s total), the resulting template is stored on
   this box encrypted with `FLO_DATA_KEY`, raw recordings are discarded
   immediately, and the template is a hint — a PIN or phone-bound session is
   still required for private data. Two actions: solid black `enroll`, hairline
   `cancel`. Progress caption `phrase 2 of 3`. Cancel mid-enroll stores nothing.
3. **Enrolled state** — caption `voice enrolled — hint only, PIN still required`,
   with two hairline actions: `[ re-enroll ]` and `[ delete my voice ]`.
4. **Persistent mic indicator** — always visible while the mic is open, never
   dismissible, three exact states:
   - `mic off` (hollow ring),
   - `mic open — nothing leaves the device` (solid black dot; gate closed, local
     detection only),
   - `mic open — listening` (solid black dot plus the existing `Listening`
     caption, `src/components/AvatarStage.tsx:186-187`).
   Guest sessions show `mic off — guest` and can only open the mic for the
   current spoken turn, with no indicator state that implies local enrollment.
5. **Delete** — one tap on `[ delete my voice ]`; the row expands in place to
   `delete voice template?` with `[ yes ]` / `[ no ]` (no stacked modal). On
   `yes`, delete all of the user's `biometric_templates` rows for
   `kind='voice'`, then re-read the count from the server and render
   `voice deleted — 0 templates stored`. The count is the proof; the UI never
   claims deletion without a server-confirmed zero.
6. **Guest behaviour** — never enrolled, never recorded: no template row, no
   private history, no `[ voice ]` row, no enrollment prompt. Guest voice turns
   still stream for the conversation itself, exactly as today.

Hint rule, enforced by the existing contract: an enroll success never sets
`AuthorizedAt` (`docs/design/DESIGN.md` §5.2). A recognition result with
`Consented=false`, empty candidate, or low confidence resolves to `guest`
(`internal/recognition/recognition.go:31-42`). The UI must not present
"recognized" as "signed in"; the caption `hint only — PIN still required` is the
only wording.

## 7. Data and privacy rules for the future implementation

- **Encryption.** Templates use the existing AES-256-GCM path: `auth.Encrypt` /
  `auth.Decrypt` in `internal/auth/crypto.go`, key decoded and length-checked in
  `internal/config/config.go:123` from `FLO_DATA_KEY` (32-byte base64). No second
  crypto path, no new key.
- **Storage shape.** Reuse `biometric_templates(id, user_id, kind,
  encrypted_blob)` (`internal/store/sqlite.go:50`) with `kind='voice'`. Store
  only the embedding, never the enrollment audio; discard the buffer after
  extraction. CRUD mirrors `SetCredential` / `GetCredential` / `DeleteCredential`
  in `internal/store/credentials.go`: the store layer takes ciphertext and never
  sees plaintext.
- **Per user, deleted with the user.** Rows carry `user_id` with
  `ON DELETE CASCADE`, and foreign keys are on (`internal/store/sqlite.go:153`,
  `internal/store/sqlite.go:170`). No user-delete path exists yet, so the phase
  that adds one must delete the templates in the same transaction rather than
  relying on the cascade alone.
- **Never in logs.** Log `userID`, `kind`, `requestId`, and counts only. No blob
  bytes, no hex, no base64, no embedding vector. The redaction bar is the one
  already proven for `FLO_DATA_KEY` in `internal/config/config_test.go:151`.
- **Never in telemetry.** `usage_events` has fixed columns — `user_id, model,
  input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok, code`
  (`internal/store/sqlite.go:73-85`). No biometric column is added. A recognition
  event may contribute at most `kind`, `latency_ms`, `ok`, and `code`; never
  candidate id, confidence, or template material.
- **15-day retention applies to conversation audio references only.**
  `SweepRetention` deletes `messages`, `conversations`, `tool_audit`, and
  `usage_events` older than the cutoff and deliberately leaves `users`,
  `biometric_templates`, and `credentials` alone (`internal/store/sqlite.go:387-390`).
  Templates live until explicit delete or user delete. No audio is stored today;
  if conversation audio references are ever added, they fall inside the 15-day
  window — templates never do.
- **Key loss is explicit.** A template that cannot be decrypted is discarded and
  the user is asked to re-enroll; never silently re-created, never logged as a
  match.

## 8. Open questions for the operator

1. **Which device is the hands-free one?** Decided by the fleet: the Surface
   Pro 4, on mains power and stationary near the main room. The two Android
   phones are mobile candidates whose realistic mode is push-to-talk while held,
   so only the Surface's result forces branch (b). The one open point: may the
   phones' diagnostic wake numbers influence branch selection at all? Default:
   no — branch (a) ships the wake word for the Surface, and the phones stay PTT.
2. **Wake phrase:** both phrases are accepted — **`olá flo` (primary)** and
   **`hey flo` (fallback)**, because Flo's household language is European
   Portuguese. `olá flo` is the phrase the household actually uses; `hey flo`
   stays accepted so an English-speaking guest can still address her. Two
   syllables cut false positives in either language, at the cost of one extra
   word.
3. **If borderline, is a new local detector in scope?** Default: only after the
   spike records BORDERLINE, and only one candidate with a reviewed license and
   no network dependency.
4. **Screen-off policy if step 10 fails (Surface):** keep the screen awake while
   listening, or restrict wake word to screen-on? Default: screen-on only until a
   Wake Lock measurement exists; no wake lock in the first implementation.
5. **Are the fixed thresholds the ship bar?** Default: yes, exactly as written
   (27/30, ≤ 1 FP per 5 min, ≤ 300 ms p95). Tighten only if household noise in
   the ambient sessions is visibly under-represented.

## 9. Spike result (fill after the run)

Do not pre-fill. One row per device, then the branch with the numbers that chose
it. Aggregate counts only — no audio, no transcripts, no template material.

| Device | Detections / 30 | Ambient FP / 50 min | Latency p95 (ms) | Latency method | Pre-gate egress | Screen-off detections / 5 | 30-min battery delta | Class (PASS / BORDERLINE / FAIL) |
|---|---|---|---|---|---|---|---|---|
| Surface Pro 4 (Windows 10) | | | | | | | | |
| Android phone | | | | | | | | |

Phone screen-off cells read `n/a — PTT while held`; the phone's gating record is
the held push-to-talk turn from step 12.

Branch taken (a / b / c): ______

Why, in one paragraph, citing the deciding numbers: ______

Operator decision recorded in `PROJECT-ROADMAP.md` on (date): ______
