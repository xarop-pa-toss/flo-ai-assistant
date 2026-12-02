---
type: frontend-reference
title: Flo avatar stage and animation
description: Six-frame stop-motion avatar, avatar mode state machine, expression tester, and monochrome UI invariants in Flo AI Assistant.
tags: [frontend, avatar, animation, ui, monochrome]
verified:
  - by: openwiki/0.9.0
    at: 2026-12-02T12:57:24.062Z
sources:
  - id: openwiki-source-8037e2358a2c4f9b2c722a11
    resource: repo://AGENTS.md
  - id: openwiki-source-e34613b7394725b70872f758
    resource: repo://PROJECT-ROADMAP.md
  - id: openwiki-source-54631e6ebf1d3b815c4a5eed
    resource: repo://src/App.tsx
  - id: openwiki-source-7c8446b7383bfa65b6d9e1b7
    resource: repo://src/index.css
  - id: openwiki-source-c457d3d1a63d5dc86f0da7ef
    resource: repo://src/types.ts
generated: { by: "pi", at: "2026-12-02T12:57:24.062Z" }
---

# Flo avatar stage and animation

Flo's visual identity is a monochrome pen-and-ink illustration rendered as a six-frame flipbook. The UI deliberately keeps only the avatar, a state caption, and mic/chat controls.

## Frame set

`AVATAR_FRAMES` maps each `AvatarFrameKey` to an asset under `public/assets/aistudio/` [repo://src/App.tsx#L10-L32]:

| Key | Label | Asset |
|-----|-------|-------|
| `base` | Idle / Smile | `/assets/aistudio/FLO_body_2a25ba3d.png` |
| `talk_mid` | Speak (Mid) | `/assets/aistudio/flo_talk_mid.png` |
| `talk_open` | Speak (Wide) | `/assets/aistudio/flo_talk_open.png` |
| `talk_o` | Speak (O) | `/assets/aistudio/flo_talk_o.png` |
| `listening` | Listening / Blink | `/assets/aistudio/flo_listening.png` |
| `thinking` | Thinking | `/assets/aistudio/flo_thinking.png` |

All six images are preloaded with `new Image()` on mount so swaps avoid flicker [repo://src/App.tsx#L110-L116]. The key union is declared in `src/types.ts` alongside `AvatarMode` (`idle | listening | thinking | speaking`) and `LiveConnectionStatus` (`disconnected | connecting | connected | error`) [repo://src/types.ts#L1-L16].

## Mode-driven animation

A 145 ms interval derives `currentFrame` from `avatarModeRef.current` plus tick counters and RMS values. Speaking uses output analyser RMS thresholds to step through `talk_o`, `talk_mid`, `talk_open`, and `base`; thinking alternates a thinking frame with an occasional listening blink; listening reacts to mic RMS or blinks periodically; idle is mostly `base` with a blink [repo://src/App.tsx#L236-L292]. Audio-driven details are documented in [Browser audio pipeline](audio-pipeline.md).

Small CSS offsets make the swap feel stop-motion: `talk_open` shifts up 2 px, `thinking` shifts up 1 px and rotates -0.5 deg, `listening` rotates 0.5 deg, others stay at zero [repo://src/App.tsx#L588-L596].

## Stage and controls

The avatar is a clickable `role="button"` that toggles the mic on click, Enter, or Space; its image uses `object-contain`, `pointer-events-none`, and `referrerPolicy="no-referrer"` inside an `aspect-[654/942]` white stage [repo://src/App.tsx#L614-L638]. Below it, a mono caption shows connection/preview status or one of `Connecting...`, `Speaking`, `Thinking...`, `Listening`, `Tap microphone to talk` [repo://src/App.tsx#L574-L586, repo://src/App.tsx#L642-L645]. The footer exposes only mic and chat buttons [repo://src/App.tsx#L648-L690].

## Expression tester and transcript drawer

Opening the chat drawer reveals an **Expression Frames** grid for all six keys. Selecting a frame sets `manualFrameOverride` and shows `Previewing: <label>` in the caption; **Auto Animate** clears the override [repo://src/App.tsx#L705-L745, repo://src/App.tsx#L574-L577]. Starting a voice or typed session clears the override so live animation resumes [repo://src/App.tsx#L326-L330, repo://src/App.tsx#L493-L500].

The same drawer hosts the transcript feed and text input; new messages scroll into view via `messagesEndRef` [repo://src/App.tsx#L119-L122, repo://src/App.tsx#L693-L802].

## Visual invariants

The root is `bg-white text-neutral-950`, frames are black-and-white pen-and-ink, typography alternates Plus Jakarta Sans and JetBrains Mono, and the global stylesheet sets a white background [repo://src/App.tsx#L598-L598, repo://src/index.css#L1-L11]. New themes, colorful UI systems, or replacing these frames are out of scope for agent changes [repo://AGENTS.md#L24-L29, repo://PROJECT-ROADMAP.md#L42-L60].

## Related pages

- [Architecture overview](../architecture/overview.md)
- [Browser audio pipeline](audio-pipeline.md)
- [End-to-end request flows](../architecture/request-flows.md)
