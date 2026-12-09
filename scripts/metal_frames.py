"""Normalize the metal headbang frames into the avatar's art format.

The five poses are drawn by the Gemini image model from `flo_body.png` as a
reference, so they arrive as 864x1244 JPEGs with compression haze. The avatar
needs what the shipped frames are: 654x942 RGBA PNGs, pure white paper, pure
black ink, no colour. This pass resizes and clips the levels so the flipbook
sits next to `flo_body.png` without looking pasted in.

Regenerating the poses: send `public/assets/aistudio/flo_body.png` to the image
model (`gemini-3.1-flash-lite-image`, response modalities TEXT+IMAGE) once per
beat, with a prompt that keeps the character, the ink style, the crop and the
shoulders, and asks for one of these five moments: hair just lifting with a
grin; thrown down shouting; swung across with eyes squeezed shut; chin up
screaming with the teeth showing; settling back with a wide laugh. Ask for the
glasses to stay round and intact in every pose. Then run this script over the
five files.

Usage:  python3 scripts/metal_frames.py [source-dir]
Default source: /tmp/metal-frames   Default output: public/assets/aistudio/metal
"""

from __future__ import annotations

import sys
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "public" / "assets" / "aistudio" / "metal"

WIDTH, HEIGHT = 654, 942
# Everything darker than INK becomes black and everything lighter than PAPER
# becomes white; the band between keeps the line's antialiasing.
INK, PAPER = 64, 200


def levels(value: int) -> int:
    scaled = (value - INK) * 255 // (PAPER - INK)
    return max(0, min(255, scaled))


def main() -> None:
    source = Path(sys.argv[1] if len(sys.argv) > 1 else "/tmp/metal-frames")
    OUT.mkdir(parents=True, exist_ok=True)

    frames = sorted(source.glob("flo_metal_*.png"))
    if len(frames) != 5:
        raise SystemExit(f"expected 5 frames in {source}, found {len(frames)}")

    for frame in frames:
        image = Image.open(frame).convert("L")
        # The model keeps a portrait crop, so a plain resize preserves the
        # framing the avatar's aspect ratio expects.
        image = image.resize((WIDTH, HEIGHT), Image.LANCZOS)
        image = image.point(levels)

        rgba = Image.merge("RGBA", (image, image, image, Image.new("L", image.size, 255)))
        path = OUT / frame.name
        rgba.save(path, optimize=True)
        print(f"{path.relative_to(ROOT)} {rgba.size} {path.stat().st_size // 1024} KiB")


if __name__ == "__main__":
    main()
