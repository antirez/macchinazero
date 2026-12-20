#!/usr/bin/env python3
"""Regenerate the original Macchina Zero masthead, wordmark and computer icon."""

import argparse
import json
import math
import random
import struct
import zlib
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
             "const skyArt = {",
             "  stars: " + json.dumps(points, separators=(",", ":")) + ",",
             "  landscape: ["]
    lines.extend(f'    "{row}",' for row in rows)
    lines.extend(["  ]", "};"])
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
    return canvas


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
    return canvas


def chunk(tag, data):
    return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))


def png(canvas, scale=1):
    """Integer enlargement keeps the pixel grid aligned at every output size."""
    colors = {None: bytes(4)}
    for row in canvas.rows:
        for color in set(row) - colors.keys():
            colors[color] = bytes.fromhex(color + "ff") * scale
    colors[None] *= scale
    pixels = b"".join((b"\0" + b"".join(colors[c] for c in row)) * scale for row in canvas.rows)
    header = struct.pack(">IIBBBBB", canvas.width * scale, canvas.height * scale, 8, 6, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(pixels, 9)) + chunk(b"IEND", b""))


def favicon():
    # Crop the keyboard and enlarge the face for a 16-pixel browser tab.
    icon = Canvas(16, 16)
    icon.rect(1, 0, 14, 16, NAVY)
    icon.rect(0, 1, 16, 14, NAVY)
    icon.rect(1, 1, 14, 14, "fff8e6")
    icon.rect(2, 2, 13, 13, "d8c6ae")
    icon.rect(2, 2, 12, 10, "242242")
    icon.rect(11, 13, 2, 1, "ec6757")
    icon.rect(3, 13, 4, 1, NAVY)
    for y, row in enumerate(computer().rows[6:11]):
        for x, color in enumerate(row[7:19]):
            if color == "8bebbb":
                icon.dot(x + 2, y + 4, color)
    return icon


def ico(icon):
    # Plain 32-bit Windows bitmaps with a bottom-up transparency mask.
    directory = struct.pack("<HHH", 0, 1, 3)
    images = b""
    for scale in (1, 2, 3):
        size = scale * icon.width
        rows = [[c for c in row for _ in range(scale)] for row in reversed(icon.rows) for _ in range(scale)]
        pixels = b"".join(bytes.fromhex(c)[::-1] + b"\xff" if c else bytes(4) for row in rows for c in row)
        stride = (size + 31) // 32 * 4
        mask = b"".join(int("".join("0" if c else "1" for c in row).ljust(stride * 8, "0"), 2)
                        .to_bytes(stride, "big") for row in rows)
        bitmap = struct.pack("<IiiHHIIiiII", 40, size, size * 2, 1, 32, 0, len(pixels), 0, 0, 0, 0)
        data = bitmap + pixels + mask
        directory += struct.pack("<BBBBHHII", size, size, 0, 0, 1, 32, len(data), 54 + len(images))
        images += data
    return directory + images


def icons():
    small = favicon()
    yield "favicon.svg", small.svg()
    yield "favicon.ico", ico(small)
    pc = computer()
    # 512px maskable artwork fits the central safe circle (radius 204.8).
    for name, size, scale in [("apple-touch-icon", 180, 5), ("icon-192", 192, 6),
                              ("icon-512", 512, 16), ("maskable", 512, 12),
                              ("monochrome", 512, 12), ("rss", 96, 3)]:
        tile = Canvas(size, size)
        mono = name == "monochrome"
        if not mono:
            tile.rect(0, 0, size, size, NAVY)
        left, top = (size - pc.width * scale) // 2, (size - pc.height * scale) // 2
        for y, row in enumerate(pc.rows):
            for x, color in enumerate(row):
                if not color:
                    continue
                if mono:
                    # Launchers tint the alpha channel. Cut out the screen and keys.
                    if color == "242242" or (color == "1d183d" and 3 <= x <= 22 and y in (14, 16, 18, 20)):
                        continue
                    color = "ffffff"
                tile.rect(left + x * scale, top + y * scale, scale, scale, color)
        yield name + ".png", png(tile)


def launch_images():
    # Apple matches startup images by exact screen pixels and orientation.
    # Work in points to keep the mascot the same size across displays.
    screens = {
        2: [(320, 568), (375, 667), (375, 812), (414, 896),
            (744, 1133), (768, 1024), (810, 1080), (820, 1180), (834, 1112),
            (834, 1194), (834, 1210), (1024, 1366), (1032, 1376)],
        3: [(360, 780), (375, 812), (390, 844), (393, 852), (402, 874),
            (414, 736), (414, 896), (420, 912), (428, 926), (430, 932), (440, 956)],
    }
    art = Canvas(224, 136)
    art.rect(0, 0, art.width, art.height, NAVY)
    for x, y in [(21, 54), (52, 23), (170, 45), (199, 72), (187, 15), (43, 82)]:
        art.rect(x - 3, y, 8, 2, "9385d5")
        art.rect(x, y - 3, 2, 8, "9385d5")
        art.rect(x, y, 2, 2, LIGHT)
    for graphic, y, scale in [(computer(), 17, 3), (logo(), 102, 2)]:
        left = (art.width - graphic.width * scale) // 2
        for j, row in enumerate(graphic.rows):
            for i, pixel in enumerate(row):
                if pixel:
                    art.rect(left + i * scale, y + j * scale, scale, scale, pixel)

    # Index zero is the background. Pad the small illustration with blank
    # scanlines instead of allocating a full tablet-sized canvas per image.
    colors = {NAVY: 0}
    for row in art.rows:
        for color in row:
            colors.setdefault(color, len(colors))
    palette = bytes.fromhex("".join(colors))
    for scale, sizes in screens.items():
        rows = [bytes(colors[c] for c in row for _ in range(scale)) for row in art.rows]
        for w, h in sizes:
            for width, height in [(w * scale, h * scale), (h * scale, w * scale)]:
                x = (width - art.width * scale) // 2
                y = (height - art.height * scale) // 2
                left, right = bytes(x + 1), bytes(width - len(rows[0]) - x)
                middle = b"".join((left + row + right) * scale for row in rows)
                pixels = bytes((width + 1) * y) + middle
                pixels += bytes((width + 1) * height - len(pixels))
                header = struct.pack(">IIBBBBB", width, height, 8, 3, 0, 0, 0)
                yield f"launch/{width}x{height}.png", (
                    b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header) + chunk(b"PLTE", palette)
                    + chunk(b"IDAT", zlib.compress(pixels, 9)) + chunk(b"IEND", b""))


def social(sky):
    # A 400 x 210 scene at 3x gives a 1200 x 630 social image.
    bg = Canvas(400, 210)
    rng = random.Random(256)
    for y, color in [(0, "191638"), (16, NAVY), (51, "262055"), (99, "2b2564"),
                     (130, "302970"), (148, "342c7a"), (157, "372f81")]:
        bg.rect(0, y, 400, 210, color)
        for x in range(y % 2, 400, 2):
            bg.dot(x, y - 1, color)
    for y, row in enumerate(sky.rows):
        bg.rows[y + 158] = row[-400:]
    for _ in range(150):
        x, y = rng.randrange(400), rng.randrange(158)
        bg.dot(x, y, "55498e" if 25 < x < 375 else "afa4e5")
    background = [row[:] for row in bg.rows]
    for x, y in [(15, 92), (382, 45), (122, 32), (320, 147), (54, 60), (260, 74),
                 (364, 112), (89, 143), (177, 19), (312, 22)]:
        bg.rect(x - 1, y, 3, 1, "9385d5")
        bg.rect(x, y - 1, 1, 3, "9385d5")
        bg.dot(x, y, LIGHT)

    def paste(image, x, y, scale):
        for j, row in enumerate(image.rows):
            for i, pixel in enumerate(row):
                if pixel:
                    bg.rect(x + i * scale, y + j * scale, scale, scale, pixel)

    paste(computer(), 161, 21, 3)
    paste(logo(), 28, 106, 4)
    yield "social.png", png(bg, 3)
    bg.rows = background
    # Leave the lettering area free of bright stars.
    for x, y in [(12, 88), (382, 46), (170, 8), (263, 28), (149, 154), (312, 153)]:
        bg.rect(x - 1, y, 3, 1, "9385d5")
        bg.rect(x, y - 1, 1, 3, "9385d5")
        bg.dot(x, y, LIGHT)
    paste(computer(), 22, 16, 1)
    paste(logo(), 55, 20, 2)
    yield "card.png", png(bg)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare without writing")
    args = parser.parse_args()
    sky, _ = scene(static=True)
    for name, data in [("sky.svg", sky.svg(stretch=True)), ("landscape.js", landscape()),
                       ("logo.svg", logo().svg()), ("computer.svg", computer().svg()),
                       *icons(), *social(sky), *launch_images()]:
        path = WEB / name
        if args.check:
            if not path.exists() or path.read_bytes() != data:
                raise SystemExit(f"{path.name} differs. Run python3 scripts/art.py to rebuild.")
        else:
            path.parent.mkdir(exist_ok=True)
            path.write_bytes(data)


if __name__ == "__main__":
    main()
