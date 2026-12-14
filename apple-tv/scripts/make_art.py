#!/usr/bin/env python3
"""Draw the tvOS app icon layers and Top Shelf images as split-flap boards.

Usage: python3 scripts/make_art.py [WORD]   (run from apple-tv/, needs Pillow
and the Inter font). WORD defaults to the App Store name in store/en-US/name.txt.
"""
import os
import sys

from PIL import Image, ImageDraw, ImageFilter, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
BRAND = os.path.join(ROOT, "FlipboardTV", "Assets.xcassets",
                     "App Icon & Top Shelf Image.brandassets")

TILE = (34, 34, 34)
EDGE = (17, 17, 17)
SPLIT = (0, 0, 0)
WHITE = (255, 255, 255)
BLUE = (0, 170, 255)
TEAL = (0, 255, 204)
PURPLE = (170, 0, 255)
GREEN = (0, 255, 127)
ORANGE = (255, 77, 0)
BG_TOP, BG_BOTTOM = (26, 26, 27), (12, 12, 13)

FONT_PATHS = [
    "/usr/share/fonts/opentype/inter/Inter-Bold.otf",
    "/Library/Fonts/Inter-Bold.otf",
    os.path.expanduser("~/Library/Fonts/Inter-Bold.otf"),
]


def font(size):
    for p in FONT_PATHS:
        if os.path.exists(p):
            return ImageFont.truetype(p, size)
    sys.exit("Inter Bold not found; install the Inter font")


def gradient(w, h):
    img = Image.new("RGB", (w, h))
    d = ImageDraw.Draw(img)
    for y in range(h):
        t = y / max(1, h - 1)
        d.line([(0, y), (w, y)], fill=tuple(round(a + (b - a) * t) for a, b in zip(BG_TOP, BG_BOTTOM)))
    return img


def tile(d, x, y, size, ch="", fill=TILE):
    """One flap: rounded square, dark edge, split line, centred white letter."""
    r = max(2, round(size * 0.06))
    edge = max(1, round(size / 120))
    d.rounded_rectangle([x, y, x + size - 1, y + size - 1], r, fill=EDGE)
    d.rounded_rectangle([x + edge, y + edge, x + size - 1 - edge, y + size - 1 - edge], r, fill=fill)
    mid = y + size // 2
    d.rectangle([x, mid, x + size - 1, mid + max(1, round(size / 70)) - 1], fill=SPLIT)
    if ch.strip():
        f = font(round(size * 0.5))
        d.text((x + size / 2, y + size / 2), ch, font=f, fill=WHITE, anchor="mm")


def icon_front(w, h, word):
    """Transparent front layer: the word on two rows, last tile in blue."""
    s = w / 400
    rows = [word[:len(word) - 3], word[len(word) - 3:] + "."] if len(word) > 5 else [word + "."]
    cols = max(len(r) for r in rows)
    gap = round(5 * s)
    size = min(round((w * 0.88 - gap * (cols - 1)) / cols), round((h * 0.8 - gap * (len(rows) - 1)) / len(rows)))
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    shadow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    d, sd = ImageDraw.Draw(img), ImageDraw.Draw(shadow)
    total_h = size * len(rows) + gap * (len(rows) - 1)
    y = (h - total_h) // 2
    for ri, row in enumerate(rows):
        row_w = size * len(row) + gap * (len(row) - 1)
        x = (w - row_w) // 2
        for ci, ch in enumerate(row):
            last = ri == len(rows) - 1 and ci == len(row) - 1
            sd.rounded_rectangle([x, y + round(4 * s), x + size, y + size + round(4 * s)], round(size * 0.06), fill=(0, 0, 0, 110))
            tile(d, x, y, size, ch, BLUE if last else TILE)
            x += size + gap
        y += size + gap
    shadow = shadow.filter(ImageFilter.GaussianBlur(6 * s))
    return Image.alpha_composite(shadow, img)


def top_shelf(w, h, word):
    """A 13 x 3 board with the word on the middle row and the side lights."""
    s = h / 720
    img = gradient(w, h)
    d = ImageDraw.Draw(img)
    cols, size, gap = 13, round(108 * s), round(11 * s)
    grid_w, grid_h = cols * size + (cols - 1) * gap, 3 * size + 2 * gap
    x0, y0 = (w - grid_w) // 2, (h - grid_h) // 2
    text = (word + ".")[:cols]
    start = (cols - len(text)) // 2
    for r in range(3):
        for c in range(cols):
            ch, fill = "", TILE
            if r == 1 and start <= c < start + len(text):
                ch = text[c - start]
            if (r, c) == (0, 10):
                fill = TEAL
            if (r, c) == (2, 2):
                fill = PURPLE
            tile(d, x0 + c * (size + gap), y0 + r * (size + gap), size, ch, fill)
    light, m = round(59 * s), round(86 * s)
    for x in (m, w - m - light):
        for i, color in enumerate((GREEN, ORANGE)):
            y = round(106 * s) + i * round(72 * s)
            d.rounded_rectangle([x, y, x + light, y + light], round(8 * s), fill=color)
    return img


def save(img, rel):
    path = os.path.join(BRAND, rel)
    img.save(path, optimize=True)
    print("wrote", os.path.relpath(path, ROOT))


def main():
    if len(sys.argv) > 1:
        word = sys.argv[1]
    else:
        with open(os.path.join(ROOT, "store", "en-US", "name.txt")) as f:
            word = f.read().strip()
    word = word.upper()
    for name, (w, h) in {
        "App Icon.imagestack/{}.imagestacklayer/Content.imageset/{}.png": (400, 240),
        "App Icon.imagestack/{}.imagestacklayer/Content.imageset/{}@2x.png": (800, 480),
        "App Icon - App Store.imagestack/{}.imagestacklayer/Content.imageset/{}.png": (1280, 768),
    }.items():
        save(icon_front(w, h, word), name.format("Front", "front"))
        save(gradient(w, h), name.format("Back", "back"))
    save(top_shelf(1920, 720, word), "Top Shelf Image.imageset/topshelf.png")
    save(top_shelf(3840, 1440, word), "Top Shelf Image.imageset/topshelf@2x.png")
    save(top_shelf(2320, 720, word), "Top Shelf Image Wide.imageset/topshelf.png")
    save(top_shelf(4640, 1440, word), "Top Shelf Image Wide.imageset/topshelf@2x.png")


if __name__ == "__main__":
    main()
