"""Repaint the Prodigy variant's nametag to read KEITH.

The model wrote FLO on all three poses and its billing ran out before it could
rewrite them, so the lettering is drawn here instead: five strokes-per-letter
capitals on the same tag, in the same ink, sized to the window the model left.
Drawing beats a font because the original lettering is marker work -- thin
strokes with round ends -- and every sans on this machine is too heavy.

Usage:  python3 scripts/prodigy_nametag.py
"""

from __future__ import annotations

from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
FRAMES = ROOT / "public" / "assets" / "aistudio" / "prodigy"

# The white window of the nametag, measured on the 654x942 frames. All three
# poses share the same body, so one rectangle serves them all.
WINDOW = (372, 766, 500, 817)
# KEITH is five letters where FLO was three, so the capitals are a little
# narrower than the model's, but they keep its cap height and stroke weight.
CAP = 34
STROKE = 5
LETTER_W = 22
GAP = 4
SUPERSAMPLE = 6


def letter_strokes(letter: str, x: float, y: float) -> list[tuple[tuple[float, float], ...]]:
    """The polyline set for one capital, in the patch's own coordinates."""
    w, h = LETTER_W, CAP
    if letter == "K":
        return [
            ((x, y), (x, y + h)),
            ((x + w, y), (x + STROKE, y + h * 0.5)),
            ((x + STROKE, y + h * 0.5), (x + w, y + h)),
        ]
    if letter == "E":
        return [
            ((x, y), (x, y + h)),
            ((x, y), (x + w, y)),
            ((x, y + h * 0.5), (x + w * 0.78, y + h * 0.5)),
            ((x, y + h), (x + w, y + h)),
        ]
    if letter == "I":
        return [((x + w / 2, y), (x + w / 2, y + h))]
    if letter == "T":
        return [
            ((x, y), (x + w, y)),
            ((x + w / 2, y + STROKE * 0.4), (x + w / 2, y + h)),
        ]
    if letter == "H":
        return [
            ((x, y), (x, y + h)),
            ((x + w, y), (x + w, y + h)),
            ((x, y + h * 0.5), (x + w, y + h * 0.5)),
        ]
    raise ValueError(letter)


def draw_name(name: str) -> Image.Image:
    """The nametag window with the name written on it, at the frame's scale."""
    size = (WINDOW[2] - WINDOW[0], WINDOW[3] - WINDOW[1])
    canvas = Image.new("L", (size[0] * SUPERSAMPLE, size[1] * SUPERSAMPLE), 255)
    draw = ImageDraw.Draw(canvas)

    total = len(name) * LETTER_W + (len(name) - 1) * GAP
    left = (size[0] - total) / 2
    top = (size[1] - CAP) / 2

    # A marker does not set type: a half-pixel of vertical wobble per letter
    # keeps the name from reading as a font.
    wobble = [0.0, 0.6, -0.4, 0.5, -0.6]
    for index, letter in enumerate(name):
        x = left + index * (LETTER_W + GAP)
        for stroke in letter_strokes(letter, x, top + wobble[index % len(wobble)]):
            points = [(px * SUPERSAMPLE, py * SUPERSAMPLE) for px, py in stroke]
            draw.line(points, fill=0, width=STROKE * SUPERSAMPLE, joint="curve")
            radius = STROKE * SUPERSAMPLE / 2
            for px, py in (points[0], points[-1]):
                draw.ellipse((px - radius, py - radius, px + radius, py + radius), fill=0)

    return canvas.resize(size, Image.LANCZOS)


def main() -> None:
    name = "KEITH"
    patch = draw_name(name)
    for path in sorted(FRAMES.glob("flo_prodigy_*.png")):
        image = Image.open(path).convert("RGB")
        # The patch covers the whole window, so it replaces the old name whole.
        image.paste(Image.merge("RGB", (patch, patch, patch)), (WINDOW[0], WINDOW[1]))
        image.save(path, optimize=True)
        print(f"{path.relative_to(ROOT)} nametag -> {name}")


if __name__ == "__main__":
    main()
