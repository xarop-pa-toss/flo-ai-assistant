---
type: "Reference"
title: "Avatar stage and drawers"
openwiki_generated: true
verified:
  - by: openwiki/0.9.0
    at: 2026-12-11T01:27:05.040Z
sources:
  - id: openwiki-source-dc62b22d51303437c254e895
    resource: repo://src/components/AvatarStage.tsx
  - id: openwiki-source-4a4bd4b212b1cecdc2fb057a
    resource: repo://src/components/ChatDrawer.tsx
  - id: openwiki-source-f82af03cb81fa69323b211f7
    resource: repo://src/components/SettingsPanel.tsx
  - id: openwiki-source-7c8446b7383bfa65b6d9e1b7
    resource: repo://src/index.css
  - id: openwiki-source-29eec79480806297c5d773b4
    resource: repo://src/ui/strings.ts
generated: { by: "pi", at: "2026-12-11T01:27:05.040Z" }
---


# Avatar stage and drawers

Flo's interface is white canvas, black ink, mono captions. The avatar is the
product; the drawers are quiet utilities layered over it.

## Frames and variants

`AVATAR_FRAMES` maps expression keys to PNGs under
`public/assets/aistudio/`: the six original poses (`base`, `talk_mid`,
`talk_open`, `talk_o`, `listening`, `thinking`), five `metal_*` headbang poses,
and three `prodigy_*` faces
[repo://src/components/AvatarStage.tsx#L8-L70]. Every frame is preloaded on
mount so expression swaps never flicker
[repo://src/components/AvatarStage.tsx#L262-L268].

The Prodigy likeness has three mouths, not six poses: `selectProdigyFrame` maps
every automatic frame onto that set so a Prodigy track never shows the
curly-haired face mid-song [repo://src/components/AvatarStage.tsx#L78-L91]. The
metal flipbook is five poses in beat order, looping as one headbang rotation
[repo://src/components/AvatarStage.tsx#L93-L110].

## Sequencer

A 145 ms `setInterval` steps one discrete frame at a time
[repo://src/components/AvatarStage.tsx#L272-L310]. Speaking selects visemes from
the output analyser RMS; thinking alternates between thinking and an attentive
blink; listening blinks every sixth tick; idle holds `base` and blinks for two
ticks (290 ms) every 52 ticks so the blink reads as motion, not a jolt
[repo://src/components/AvatarStage.tsx#L112-L158]. `frameOffsetClass` adds a
sub-pixel stop-motion tilt per pose, and only tilts the listening frame while Flo
is actually listening [repo://src/components/AvatarStage.tsx#L160-L177].

## Stage

`AvatarStage` renders a `w-full` frame box at `aspect-[654/942]` with
`object-contain`, role `button`, tab focus, Enter/Space activation, and a
listening/stop `aria-label`; the caption below repeats the state in mono
[repo://src/components/AvatarStage.tsx#L332-L384]. `interactive={false}` turns it
into decorative art for the lock screen, and `size="compact"` keeps the PIN pad
above the fold on a phone [repo://src/components/AvatarStage.tsx#L186-L215,
repo://src/components/AvatarStage.tsx#L360-L370].

## Chat drawer

`ChatDrawer` is the typed surface: transcript bubbles, rich-text rendering,
inline tool detail, the music rows inside a tool result, and the confirmation
sheet [repo://src/components/ChatDrawer.tsx#L1-L40]. Tool detail renders a
structured card rather than raw JSON, and the confirmation sheet blocks the
destructive call until the actor approves or cancels
[repo://src/components/ChatDrawer.tsx#L150-L260]. The expression tester lives in
the same drawer and only affects presentation; starting voice or typed chat
clears the manual override so live animation resumes.

## Settings drawer

`SettingsPanel` has three sections — `model`, `usage`, and `music` — and opens
with an admin-PIN elevation gate: any `elevation_required` response switches the
body to `PinPad`, and elevation only lives for the configured window
[repo://src/components/SettingsPanel.tsx#L230-L255,
repo://src/components/SettingsPanel.tsx#L632-L655]. `model` edits the provider,
models, plan tier, and the encrypted OpenCode key; `usage` shows the provider
allowance; `music` shows the Soulbeet MCP endpoint, link status, and
connect/disconnect controls
[repo://src/components/SettingsPanel.tsx#L895-L905,
repo://src/components/SettingsPanel.tsx#L970-L1010].

## Monochrome rules

`src/index.css` defines Plus Jakarta Sans and JetBrains Mono on pure white with
near-black text, and reduced-motion disables smooth scrolling and the composer
pulse while exempting the avatar's 145 ms flipbook as identity-bearing state
[repo://src/index.css#L1-L33]. All user copy lives in `src/ui/strings.ts` in
European Portuguese; new labels are added there, never inlined in English
[repo://src/ui/strings.ts#L1-L20]. New themes or replacement art are out of
scope by project rule.

## Related pages

- [Frontend audio pipeline](audio-pipeline.md)
- [Build and run](../operations/build-and-run.md)
