#!/usr/bin/env python3
"""Regenerate the Miniere typeface. Only this art tool needs fontTools."""

from pathlib import Path

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.agl import UV2AGL

# Hand-set, five columns per glyph. Each hex pair encodes one row.
patterns = """
A 0e11111f111111
B 1e11111e11111e
C 0f10101010100f
D 1e11111111111e
E 1f10101e10101f
F 1f10101e101010
G 0f10101711110f
H 1111111f111111
I 07020202020207
J 0702020212120c
K 11121418141211
L 1010101010101f
M 111b1515111111
N 11191515131111
O 0e11111111110e
P 1e11111e101010
Q 0e11111115120d
R 1e11111e141211
S 0f10100e01011e
T 1f040404040404
U 1111111111110e
V 111111110a0a04
W 1111111515150a
X 11110a040a1111
Y 11110a04040404
Z 1f01020408101f
0 0e11131519110e
1 040c040404040e
2 1e01010e10101f
3 1e01010e01011e
4 02060a121f0202
5 1f10101e01011e
6 0e10101e11110e
7 1f010204080808
8 0e11110e11110e
9 0e11110f01010e
. 00000000000303
, 00000000000302
: 00030000000300
- 0000000f000000
/ 01010204081010
+ 0004041f040400
! 01010101010001
? 0e110102040004
< 01020408040201
> 08040201020408
% 19190204081313
_ 0000000000001f
"""


def build():
    font = FontBuilder(1000, isTTF=True)
    # Pin the original artwork timestamp for byte-for-byte regeneration.
    font.font.recalcTimestamp = False
    font.font["head"].created = font.font["head"].modified = 3880372138
    glyphs = {name: TTGlyphPen(None).glyph() for name in (".notdef", "space")}
    metrics = {".notdef": (600, 0), "space": (380, 0)}
    mapping = {32: "space"}
    for line in patterns.strip().splitlines():
        char, encoded = line.split()
        rows = bytes.fromhex(encoded)
        name = UV2AGL[ord(char)]
        mapping[ord(char)] = name
        if char.isalpha():
            mapping[ord(char.lower())] = name
        low = min((n & -n).bit_length() - 1 for n in rows if n)
        width = max(rows).bit_length() - low
        pen = TTGlyphPen(None)
        for i, row in enumerate(rows):
            j = 0
            while j < width:
                if not row & (1 << (width + low - 1 - j)):
                    j += 1
                    continue
                end = j + 1
                while end < width and row & (1 << (width + low - 1 - end)):
                    end += 1
                x, right = j * 100, end * 100 + 16
                y, top = (6 - i) * 100, (7 - i) * 100
                pen.moveTo((x, y))
                pen.lineTo((x, top))
                pen.lineTo((right, top))
                pen.lineTo((right, y))
                pen.closePath()
                j = end
        glyphs[name] = pen.glyph()
        metrics[name] = (100 * width + 128, 0)

    font.setupGlyphOrder(list(glyphs))
    font.setupCharacterMap(mapping)
    font.setupGlyf(glyphs)
    font.setupHorizontalMetrics(metrics)
    font.setupHorizontalHeader(ascent=850, descent=-150)
    font.setupNameTable({
        "familyName": "Miniera", "styleName": "Regular", "psName": "Miniera",
        "fullName": "Miniera", "uniqueFontIdentifier": "Miniere MZ 1",
    })
    font.setupOS2(sTypoAscender=850, sTypoDescender=-150, usWinAscent=850, usWinDescent=150)
    font.setupPost()
    font.setupMaxp()
    return font


if __name__ == "__main__":
    build().save(Path(__file__).resolve().parents[1] / "web" / "miniere.ttf")
