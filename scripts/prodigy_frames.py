"""Normalize the Prodigy face into the avatar's art format, keeping the green.

This is the one avatar variant with colour: the two side mohawks are bright
green on purpose. So the levels pass cannot be the metal flipbook's
black-and-white clip -- it whitens the paper and crushes the ink without
touching a saturated channel, which is exactly what keeps the mohawks green.

Regenerating: send `public/assets/aistudio/flo_body.png` to
`gemini-3.1-flash-lite-image` with a prompt that keeps the character, the ink
style, the crop, the glasses and the shoulders, and that removes the curly
hair completely in favour of a shaved dome with two bright green side mohawks
and heavy blotched black eyeshadow (Keith Flint, The Prodigy). Then feed the
result back as the reference twice more, asking for only the mouth to change:
slightly open for `prod_talk_mid`, wide open shouting for `prod_talk_open`.

Usage:  python3 scripts/prodigy_frames.py [source-dir]
Default source: /tmp/prodigy-frames   Default output: public/assets/aistudio/prodigy
"""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "public" / "assets" / "aistudio" / "prodigy"

WIDTH, HEIGHT = 654, 942
# Paper is anything the camera made nearly white; ink is anything nearly black.
# Everything between keeps its line antialiasing, and colour is never clipped.
PAPER, INK = 236, 52


def clip_levels(pixels: np.ndarray) -> np.ndarray:
    """Whiten the paper, crush the ink, leave every colour channel alone."""
    ink = pixels.max(axis=2) <= INK
    paper = pixels.min(axis=2) >= PAPER
    pixels[ink] = 0
    pixels[paper] = 255
    return pixels


def main() -> None:
    source = Path(sys.argv[1] if len(sys.argv) > 1 else "/tmp/prodigy-frames")
    OUT.mkdir(parents=True, exist_ok=True)

    for name, target_name in (
        ("prod_long", "base"),
        ("prod_long_mid", "talk_mid"),
        ("prod_long_open", "talk_open"),
    ):
        path = source / f"{name}.png"
        if not path.exists():
            raise SystemExit(f"missing {path}")

        image = Image.open(path).convert("RGB").resize((WIDTH, HEIGHT), Image.LANCZOS)
        pixels = clip_levels(np.array(image, dtype=np.uint8))

        target = OUT / f"flo_prodigy_{target_name}.png"
        Image.fromarray(pixels, mode="RGB").convert("RGBA").save(target, optimize=True)
        print(f"{target.relative_to(ROOT)} {image.size} {target.stat().st_size // 1024} KiB")


if __name__ == "__main__":
    main()
