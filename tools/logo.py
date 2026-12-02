"""Draws macoine's mark and its README banner:

    python3 tools/logo.py

assets/banner.webp (the README header, the sun glittering on the lake) with assets/banner.png
(the same banner, still, for reduced motion).

The mark is 32x32 pixel art, Deskline's, Sightline's and Hostline's sibling: a window, its title
bar with three dots in the dusk, open onto Lake Tahoe at dusk (Tahoe 26 is the macOS macoine
runs). The sky is the dusk from luannzin.com's dither strip (violet at the top, plum, ember, gold
at the horizon) in a 4x4 Bayer ordered dither, a dark ridge on either side, the sun setting
between them and its light broken up on the water. Pixels are placed one by one and scaled up
with nearest-neighbour, so every size stays crisp.

The banner is the same world at banner size: a field of dots on a grid dithered from the night
down to the dusk glow, the mark, and the name in a 5x7 pixel face drawn here.
"""

import math
import os

from PIL import Image

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "assets")


def rgb(h):
    return tuple(int(h[i : i + 2], 16) for i in (1, 3, 5)) + (255,)


NIGHT = rgb("#110d24")
DUSK = [rgb("#3a2a6b"), rgb("#7a3361"), rgb("#e0703f"), rgb("#ffd180")]
LINE = rgb("#1a1424")  # outlines
WALL = rgb("#e8e4f0")
WALL_LIT = rgb("#ffffff")
WALL_SHADE = rgb("#b4acc8")
DEEP = rgb("#1c1640")  # the ridges, a step above the night
INK = rgb("#f5f5f5")
MUTED = rgb("#b2b2b2")
CLEAR = (0, 0, 0, 0)
BAYER = ((0, 8, 2, 10), (12, 4, 14, 6), (3, 11, 1, 9), (15, 7, 13, 5))


def dither(ramp, t, x, y):
    """Colour of cell (x, y) at position t (0..1) along `ramp`, ordered-dithered."""
    step = t * (len(ramp) - 1) + BAYER[y % 4][x % 4] / 16 - 0.5
    return ramp[max(0, min(len(ramp) - 1, round(step)))]


TOP, HORIZON, BOTTOM = 9, 20, 27  # the view: sky from TOP, water from HORIZON down to BOTTOM
SUN = (17.0, 19.8, 4.2)  # its centre, just under the horizon, and its radius
GLITTER = 12  # frames in one loop of the water's glitter


def ridge(x):
    """The top row of the ridges at column x: a low peak on each side, the sun's valley between."""
    left = 15 + abs(x - 5) * 0.6
    right = 16 + abs(x - 27) * 0.55
    return min(left, right)


def mark(frame=0):
    """The 32x32 mark at `frame` of the glitter's loop."""
    img = Image.new("RGBA", (32, 32), CLEAR)
    px = img.load()

    def rect(x0, y0, x1, y1, c):
        for y in range(y0, y1 + 1):
            for x in range(x0, x1 + 1):
                px[x, y] = c

    # the window: outline, a title bar lit from the upper left, three dots in the dusk
    rect(1, 3, 30, 28, LINE)
    rect(2, 4, 29, 7, WALL)
    rect(2, 4, 29, 4, WALL_LIT)
    rect(2, 4, 2, 7, WALL_LIT)
    rect(29, 5, 29, 7, WALL_SHADE)
    for i, c in enumerate((DUSK[2], DUSK[1], DUSK[0])):
        rect(4 + 3 * i, 5, 5 + 3 * i, 6, c)
    for x, y in ((1, 3), (30, 3), (1, 28), (30, 28)):  # rounded corners
        px[x, y] = CLEAR

    sx, sy, sr = SUN
    for y in range(TOP, BOTTOM + 1):
        for x in range(2, 30):
            if y < HORIZON:
                # the sky, violet at the top down to gold at the horizon, the sun in front of it
                # and the ridges in front of both
                if y >= ridge(x):
                    c = DEEP
                elif (x + 0.5 - sx) ** 2 + (y + 0.5 - sy) ** 2 < sr * sr:
                    inner = (x + 0.5 - sx) ** 2 + (y + 0.5 - sy) ** 2 < (sr - 1.4) ** 2
                    c = WALL_LIT if inner else DUSK[3]
                else:
                    c = dither(DUSK, (y - TOP) / (HORIZON - TOP), x, y)
            else:
                # the water: the sky mirrored and darker, the ridges' reflection in the deep
                above = 2 * HORIZON - 1 - y
                if above >= ridge(x):
                    c = DEEP
                else:
                    c = dither([DEEP, DUSK[0], DUSK[1], DUSK[2]], 0.8 - 0.8 * (y - HORIZON) / (BOTTOM - HORIZON), x, y)
            px[x, y] = c

    # the sun's light on the water: a ripple every other row under it, shorter and cooler the
    # further from the sun, swaying and stretching with the frame; whole turns of the phase, so
    # the loop has no seam
    phase = 2 * math.pi * frame / GLITTER
    for k, (half, c) in enumerate(((3.0, DUSK[3]), (2.4, WALL_LIT), (1.8, DUSK[3]), (1.2, DUSK[2]))):
        y = HORIZON + 1 + 2 * k
        half *= 1 + 0.35 * math.sin(phase + k * 2.1)
        mid = sx + 0.9 * k * math.sin(phase + k * 1.7) / 3
        for x in range(round(mid - half), round(mid + half)):
            px[x, y] = c
    return img


def scaled(img, size):
    """Nearest-neighbour up to `size`, a whole multiple of 32, so every art pixel stays square."""
    return img.resize((size, size), Image.NEAREST)


# 5x7 pixel face for the banner: one string of 35 cells per glyph, rows top to bottom.
FONT = {
    "A": ".###.#...##...#######...##...##...#",
    "B": "####.#...##...#####.#...##...#####.",
    "C": ".###.#...##....#....#....#...#.###.",
    "E": "######....#....####.#....#....#####",
    "G": ".###.#...##....#.####...##...#.####",
    "I": ".###...#....#....#....#....#...###.",
    "K": "#...##..#.#.#..##...#.#..#..#.#...#",
    "L": "#....#....#....#....#....#....#####",
    "M": "#...###.###.#.##.#.##...##...##...#",
    "N": "#...###..##.#.##..###...##...##...#",
    "O": ".###.#...##...##...##...##...#.###.",
    "P": "####.#...##...#####.#....#....#....",
    "R": "####.#...##...#####.#.#..#..#.#...#",
    "S": ".#####....#.....###.....#....#####.",
    "T": "#####..#....#....#....#....#....#..",
    "U": "#...##...##...##...##...##...#.###.",
    "V": "#...##...##...##...##...#.#.#...#..",
    "X": "#...##...#.#.#...#...#.#.#...##...#",
    "Y": "#...##...#.#.#...#....#....#....#..",
    "·": "." * 17 + "#" + "." * 17,
    " ": "." * 35,
}


def text(img, s, x, y, scale, color):
    """Draw `s` in the 5x7 face, `scale` image pixels per font pixel, 1 font pixel between
    letters."""
    px = img.load()
    for ch in s.upper():
        for i, c in enumerate(FONT[ch]):
            if c == "#":
                gx, gy = x + (i % 5) * scale, y + (i // 5) * scale
                for yy in range(gy, gy + scale):
                    for xx in range(gx, gx + scale):
                        px[xx, yy] = color
        x += 6 * scale


def field(w, h, glow, reach, cell=4):
    """A field of dots on a grid, night at the top dithering down to the dusk glow at `glow`."""
    img = Image.new("RGBA", (w, h), NIGHT)
    px = img.load()
    ramp = [NIGHT] + DUSK
    for y in range(0, h, cell):
        for x in range(0, w, cell):
            near = max(0.0, 1 - ((x - glow[0]) ** 2 + ((y - glow[1]) * 1.6) ** 2) ** 0.5 / reach)
            t = max(near ** 1.6, 0.08 + 0.25 * (y / h) ** 2)
            c = dither(ramp, t, x // cell, y // cell)
            if c != NIGHT:
                for yy in range(y, min(h, y + cell - 1)):  # a dot, with a 1px gap: the grid shows
                    for xx in range(x, min(w, x + cell - 1)):
                        px[xx, yy] = c
    return img


def banner(frame=0):
    """1600x420: the field with the glow at the bottom right, where the mark sits, the name
    and two lines in the pixel face."""
    img = field(1600, 420, (1300, 330), 900)
    img.alpha_composite(scaled(mark(frame), 256), (1172, 82))
    text(img, "MACOINE", 110, 120, 14, INK)
    text(img, "MACOS ON YOUR LINUX PC", 112, 260, 4, INK)
    text(img, "A BOOT ENTRY · METAL ON YOUR GPU · KVM", 112, 310, 3, MUTED)
    return img


def main():
    os.makedirs(ROOT, exist_ok=True)
    banner().save(os.path.join(ROOT, "banner.png"))
    # The README shows this one; banner.png stays for prefers-reduced-motion.
    loop = [banner(f) for f in range(GLITTER)]
    loop[0].save(
        os.path.join(ROOT, "banner.webp"),
        save_all=True,
        append_images=loop[1:],
        duration=140,
        loop=0,
        lossless=True,
        method=6,
    )
    print("wrote", ", ".join(sorted(os.listdir(ROOT))))


if __name__ == "__main__":
    main()
