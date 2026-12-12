#!/usr/bin/env python3
"""Regenerate the original Macchina Zero masthead, wordmark and computer icon."""

import argparse
import json
import math
import random
from itertools import groupby
from pathlib import Path

WEB = Path(__file__).resolve().parents[1] / "web"
NAVY, WALL, GLOW = "1f1b48", "30275e", "ffb478"
PINK, PEACH, GOLD, LIGHT = "d17497", "ffa487", "ffda88", "fff2bb"


class Canvas:
    """Draw on an integer grid. Empty pixels remain transparent."""

    def __init__(self, width, height):
        self.width = width
        self.height = height
        self.rows = [[None] * width for _ in range(height)]

    def rect(self, x, y, width, height, color):
        for j in range(max(y, 0), min(y + height, self.height)):
            for i in range(max(x, 0), min(x + width, self.width)):
                self.rows[j][i] = color

    def dot(self, x, y, color):
        self.rect(x, y, 1, 1, color)

    def svg(self, stretch=False):
        # Encode continuous horizontal runs in one SVG path per color.
        paths = {}
        for y, row in enumerate(self.rows):
            x = 0
            for color, pixels in groupby(row):
                width = len(list(pixels))
                if color:
                    paths.setdefault(color, []).append(f"M{x} {y}h{width}v1H{x}z")
                x += width

        aspect = 'preserveAspectRatio="none" ' if stretch else ""
        lines = [
            f'<svg {aspect}xmlns="http://www.w3.org/2000/svg" '
            f'viewBox="0 0 {self.width} {self.height}" shape-rendering="crispEdges">'
        ]
        for color, runs in paths.items():
            lines.append(f'<path fill="#{color}" d="{"".join(runs)}"/>')
        lines.append("</svg>")
        return ("\n".join(lines) + "\n").encode("ascii")


def stars(rng):
    for _ in range(75):
        x = rng.randrange(519)
        y = rng.randrange(2, 27 if x < 205 else 19)
        if 10 < x < 192 and y > 11:
            continue
        yield x, y, rng.randrange(4)
    bright = [(15, 6), (188, 12), (228, 6), (277, 17), (314, 6), (384, 10),
             (475, 6), (504, 17)]
    for x, y in bright:
        yield x, y, 4


def sunset(canvas, points):
    rect, dot = canvas.rect, canvas.dot
    # Keep the area behind the wordmark dark. Dither the edge of each band.
    rect(0, 0, canvas.width, canvas.height, "372f81")
    bands = [(11, "473e92"), (17, "5c4ba2"), (22, "8055a6"), (26, "ac649e"),
             (30, PINK), (34, "ef888e"), (38, PEACH), (42, "ffbd83")]
    for top, color in bands:
        for y in range(top, canvas.height):
            start = 270 - top * 3 - (y - top) * 2
            rect(start, y, canvas.width, 1, color)
            for dx in range(y % 2, 11, 2):
                dot(start - dx, y, color)

    for x, y, kind in points:
        if kind < 4:
            dot(x, y, ("a59cda", "7769bf", "968ecb", LIGHT)[kind])
            continue
        rect(x - 1, y, 3, 1, "afa4e5")
        rect(x, y - 1, 1, 3, "afa4e5")
        dot(x, y, LIGHT)
    for y in range(-10, 11):
        radius = round(math.sqrt(105 - y * y))
        rect(421 - radius, 23 + y, radius * 2 + 1, 1, LIGHT if y < 5 else GOLD)

    clouds = [(307, 23, 26), (399, 25, 11), (426, 28, 21), (247, 26, 22),
              (344, 17, 13), (469, 20, 37), (276, 30, 30), (367, 29, 25)]
    for x, y, width in clouds:
        color = PINK if y < 25 else PEACH
        rect(x, y, width, 1, color)
        rect(x + 3, y - 1, width // 2, 1, color)
        rect(x + width + 3, y, 4, 1, PINK)


def hills(canvas, rng):
    far = [(120, 52), (211, 36), (226, 39), (260, 28), (282, 36), (300, 33),
           (312, 36), (347, 26), (369, 38), (398, 34), (417, 40), (449, 28),
           (468, 35), (502, 24), (519, 28)]
    near = [(129, 52), (208, 35), (227, 41), (241, 38), (260, 41), (287, 33),
            (311, 41), (336, 34), (357, 41), (381, 35), (407, 42), (427, 37),
            (455, 40), (475, 34), (491, 37), (514, 28), (519, 30)]
    for points, color in [(far, "925695"), (near, "5c428a")]:
        for (x0, y0), (x1, y1) in zip(points, points[1:]):
            for x in range(x0, x1 + 1):
                y = y0 + (y1 - y0) * (x - x0) / (x1 - x0)
                canvas.rect(x, int(y + rng.uniform(-0.6, 0.6)), 1, canvas.height, color)


def town(canvas, rng, x, end, low, high, color):
    while x < end:
        width = rng.randrange(3, 10)
        y = rng.randint(low, high)
        canvas.rect(x, y, width, 30, color)
        if rng.random() > 0.5:
            canvas.rect(x + 1, y - 1, width - 2, 1, color)
        if rng.random() > 0.5:
            canvas.rect(x + 1, y - 3, 1, 3, color)
        for i in range(x + 1, x + width - 1, 3):
            for j in range(y + 2, 50, 4):
                if rng.random() > 0.65:
                    canvas.dot(i, j, rng.choice([GLOW, "9e6d9a", "665494"]))
        x += width


def landmarks(canvas):
    rect, dot = canvas.rect, canvas.dot
    for x, y in [(310, 27), (392, 24)]:
        rect(x, y, 7, 30, WALL)
        rect(x - 1, y + 5, 9, 1, WALL)
        rect(x - 1, y - 1, 9, 1, WALL)
        for j in range(4):
            rect(x + j, y - 2 - j * 2, 7 - 2 * j, 2, WALL)
        for j in range(2):
            rect(x + 1 + 3 * j, y + 1, 2, 3, GLOW)
        rect(x + 1, y + 9, 1, 3, "74518c")

    # Cupola, lantern, ribs and cross.
    x = 366
    rect(x - 3, 16, 7, 6, NAVY)
    rect(x - 2, 14, 5, 2, NAVY)
    rect(x - 1, 12, 3, 3, NAVY)
    rect(x, 8, 1, 6, NAVY)
    rect(x - 1, 10, 3, 1, NAVY)
    for i in [-2, 0, 2]:
        rect(x + i, 17, 1, 2, GLOW)
    for j, width in enumerate([4, 6, 7, 8, 9, 10, 10, 11, 11, 12, 12, 12, 13, 13]):
        rect(x - width, 20 + j, width * 2 + 1, 1, WALL)
        for rib in [-1, -0.48, 0, 0.48, 1]:
            dot(x + int(rib * width), 20 + j, NAVY)
        if j > 1:
            dot(x + width - 1, 20 + j, "bd6a87")
    rect(x - 14, 34, 29, 2, NAVY)
    rect(x - 12, 36, 25, 14, NAVY)
    for i in range(-10, 11, 4):
        rect(x + i, 37, 2, 3, GLOW)

    # The amphitheatre's broken upper edge and three rows of arches.
    for i in range(47):
        x = 433 + i
        y = 24 + min(11, max(0, (i - 11) // 2))
        if i < 6:
            y += 2 - i // 3
        rect(x, y, 1, 52, WALL)
        dot(x, y, GLOW)
        dot(x, y + 1, "b46087")
        for arch in [29, 35, 41]:
            if arch > y + 2:
                dot(x, arch + 4, "80528c")
                if i % 5 in (1, 2, 3):
                    inset = 0 if i % 5 == 2 else 1
                    rect(x, arch + inset, 1, 3 - inset, PEACH if arch <= 35 else "b56994")


def scene(static):
    # Keep the seed and drawing order stable across regenerations.
    canvas = Canvas(520, 52)
    rng = random.Random(64)
    points = list(stars(rng))
    if static:
        sunset(canvas, points)
    hills(canvas, rng)
    town(canvas, rng, 202, 520, 37, 44, "3c3275")
    landmarks(canvas)
    town(canvas, rng, 184, 299, 42, 49, WALL)
    town(canvas, rng, 266, 354, 40, 47, NAVY)
    town(canvas, rng, 375, 434, 41, 46, NAVY)
    town(canvas, rng, 428, 520, 45, 48, NAVY)

    cypresses = [(293, 30), (300, 34), (337, 31), (342, 35), (406, 30),
                 (411, 32), (486, 27), (493, 29), (513, 21), (507, 26)]
    for x, y in cypresses:
        canvas.rect(x - 1, y + 3, 3, 12, NAVY)
        canvas.rect(x - 2, y + 7, 5, 6, NAVY)
        canvas.rect(x, y, 1, 28, NAVY)
    for x in range(220):
        canvas.rect(x, 51 - round((x / 220) ** 3 * 6), 1, 10, NAVY)
    canvas.rect(0, 50, 520, 2, NAVY)
    return canvas, points


def landscape():
    """Keep the original pixels but let sky.js change their colors."""
    canvas, points = scene(static=False)
    colors = ["925695", "5c428a", "3c3275", WALL, NAVY, GLOW, "9e6d9a",
              "665494", "74518c", "bd6a87", "b46087", "80528c", PEACH, "b56994"]
    codes = {color: format(i, "x") for i, color in enumerate(colors, 1)}
    codes[None] = "0"  # Transparent sky.
    rows = ["".join(codes[pixel] for pixel in row).rstrip("0") for row in canvas.rows]
    lines = ["// Generated by scripts/art.py.",
             "export const stars = " + json.dumps(points, separators=(",", ":")) + ";",
             "export const landscape = ["]
    lines.extend(f'  "{row}",' for row in rows)
    lines.append("];")
    return ("\n".join(lines) + "\n").encode("ascii")


def logo():
    font = {
        "M": "1100011 1110111 1111111 1101011 1100011 1100011 1100011",
        "A": "011110 110011 110011 111111 110011 110011 110011",
        "C": "011110 110011 110000 110000 110000 110011 011110",
        "H": "110011 110011 110011 111111 110011 110011 110011",
        "I": "1111 0110 0110 0110 0110 0110 1111",
        "N": "110011 111011 111011 111111 110111 110111 110011",
        "Z": "111111 000011 000110 001100 011000 110000 111111",
        "E": "111111 110000 110000 111110 110000 110000 111111",
        "R": "111110 110011 110011 111110 110110 110011 110011",
        "O": "011110 110011 110011 110011 110011 110011 011110",
    }
    canvas = Canvas(86, 9)
    for shadow in (1, 0):
        x = 0
        ink = "fff8e6"
        for char in "MACCHINA ZERO":
            if char == " ":
                x += 3
                ink = "ffdb72"
                continue
            color = NAVY if shadow else ink
            rows = font[char].split()
            for y, row in enumerate(rows):
                for i, pixel in enumerate(row):
                    if pixel == "1":
                        canvas.dot(x + i, y + shadow, color)
            x += 1 + len(rows[0])
    return canvas.svg()


def computer():
    colors = {"#": "1d183d", "w": "fff8e6", "c": "d8c6ae", "v": "9f88a7",
              "b": "242242", "t": "8bebbb", "r": "ec6757"}
    drawing = [
        "  ######################  ",
        " #wwwwwwwwwwwwwwwwwwwwww# ",
        " #wccccccccccccccccccccv# ",
        " #wc##################cv# ",
        " #wc#bbbbbbbbbbbbbbbb#cv# ",
        " #wc#bbbbbbbbbbbbbbbb#cv# ",
        " #wc#bbbbbttbbttbbbbb#cv# ",
        " #wc#bbbbbttbbttbbbbb#cv# ",
        " #wc#bbbbbbbbbbbbbbbb#cv# ",
        " #wc#bbbttbbbbbbttbbb#cv# ",
        " #wc#bbbbbttttttbbbbb#cv# ",
        " #wc#bbbbbbbbbbbbbbbb#cv# ",
        " #wc##################cv# ",
        " #wccccccccccccccccccccv# ",
        " #wcc######ccccccccrrccv# ",
        " #vvvvvvvvvvvvvvvvvvvvvv# ",
        "  ######################  ",
        " #wwwwwwwwwwwwwwwwwwwwww# ",
        " #cc##c##c##c##c##c##ccv# ",
        "#wccccccccccccccccccccccv#",
        "#cc###c##########c###cccv#",
        "#vvvvvvvvvvvvvvvvvvvvvvvv#",
        " ######################## ",
    ]
    canvas = Canvas(26, 23)
    for y, row in enumerate(drawing):
        for x, pixel in enumerate(row):
            if pixel != " ":
                canvas.dot(x, y, colors[pixel])
    return canvas.svg()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare without writing")
    args = parser.parse_args()
    sky, _ = scene(static=True)
    for name, data in [("sky.svg", sky.svg(stretch=True)), ("landscape.js", landscape()),
                       ("logo.svg", logo()), ("computer.svg", computer())]:
        path = WEB / name
        if args.check:
            if not path.exists() or path.read_bytes() != data:
                raise SystemExit(f"{path.name} differs. Run python3 scripts/art.py to rebuild.")
        else:
            path.write_bytes(data)


if __name__ == "__main__":
    main()
