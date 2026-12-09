"""Build the Prodigy variant's three frames from the model's raw output.

This is the one avatar variant with colour: the two side mohawks are bright
green on purpose. So the levels pass cannot be the metal flipbook's
black-and-white clip -- it whitens the paper and crushes the ink without
touching a saturated channel, which is exactly what keeps the mohawks green.

The raw frames come from `gemini-3.1-flash-lite-image`, chained: the first call
takes `public/assets/aistudio/flo_body.png` as the reference and asks for the
curly hair removed in favour of a shaved dome with two long bright green side
mohawks, heavy blotched black eyeshadow, and a nametag reading KEITH instead
of FLO. The two mouth poses then take that result as their reference.

Chaining preserves the character but not the pixels: each re-render nudges the
shirt, the stripes and the tag by a few pixels, which at 7 fps reads as the
whole body jittering. So the two mouth poses are not used whole. Only the part
of the face that actually changed is copied onto the base frame, which pins the
body, the shoulders and the nametag to one drawing.

Usage:  python3 scripts/prodigy_frames.py [raw-dir]
Default raw dir: /tmp/prodigy-frames   Output: public/assets/aistudio/prodigy
"""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np
from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "public" / "assets" / "aistudio" / "prodigy"

WIDTH, HEIGHT = 654, 942
# Paper is anything the camera made nearly white; ink is anything nearly black.
# Everything between keeps its line antialiasing, and colour is never clipped.
PAPER, INK = 236, 52
# Below this row the mouth poses are body drift, not expression: discarded.
FACE_FLOOR = 760
# A changed pixel is a changed pixel; the halo hides the seam on white skin.
CHANGE, HALO = 60, 13


def clip_levels(pixels: np.ndarray) -> np.ndarray:
    """Whiten the paper, crush the ink, leave every colour channel alone."""
    ink = pixels.max(axis=2) <= INK
    paper = pixels.min(axis=2) >= PAPER
    pixels[ink] = 0
    pixels[paper] = 255
    return pixels


def compose_mouth(base: Image.Image, variant: Image.Image) -> Image.Image:
    """The variant's mouth on the base's body, so nothing else can move."""
    changed = np.abs(np.array(variant).astype(int) - np.array(base).astype(int)).max(axis=2) > CHANGE
    changed[FACE_FLOOR:, :] = False
    mask = Image.fromarray((changed * 255).astype(np.uint8)).filter(ImageFilter.MaxFilter(HALO))

    composed = base.copy()
    composed.paste(variant, (0, 0), mask)
    return composed


def main() -> None:
    source = Path(sys.argv[1] if len(sys.argv) > 1 else "/tmp/prodigy-frames")
    OUT.mkdir(parents=True, exist_ok=True)

    base = Image.open(source / "prod_keith.png").convert("RGB")
    poses = {
        "base": base,
        "talk_mid": compose_mouth(base, Image.open(source / "prod_keith_mid2.png").convert("RGB")),
        "talk_open": compose_mouth(base, Image.open(source / "prod_keith_open.png").convert("RGB")),
    }

    for name, image in poses.items():
        frame = image.resize((WIDTH, HEIGHT), Image.LANCZOS)
        pixels = clip_levels(np.array(frame, dtype=np.uint8))

        target = OUT / f"flo_prodigy_{name}.png"
        Image.fromarray(pixels, mode="RGB").convert("RGBA").save(target, optimize=True)
        print(f"{target.relative_to(ROOT)} {frame.size} {target.stat().st_size // 1024} KiB")


if __name__ == "__main__":
    main()
