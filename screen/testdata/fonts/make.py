# /// script
# requires-python = ">=3.12"
# dependencies = ["fonttools==4.60.1"]
# ///
"""Build the fixture fonts of screen/fallback_test.go.

Run: uv run screen/testdata/fonts/make.py

Each font is a pixel font: 1000 units per em, 100 units per pixel, so at
10 px each pixel is 1 px. U+4E2D draws the bitmap GLYPHS[name] (rows from the
top, the last row on the baseline), with an advance of 6 px.
"""

from pathlib import Path

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.t2CharStringPen import T2CharStringPen
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib.ttCollection import TTCollection

GLYPHS = {
    "A": ["..#..", "#####", "#.#.#", "#####", "..#..", "..#..", "..#.."],
    "B": ["#####", "#...#", "#.#.#", "#...#", "#####", "..#..", "..#.."],
}
PX, ADV = 100, 600
OUT = Path(__file__).parent


def draw(pen, rows):
    for y, row in enumerate(reversed(rows)):
        for x, c in enumerate(row):
            if c == "#":
                pen.moveTo((x * PX, y * PX))
                pen.lineTo((x * PX, (y + 1) * PX))
                pen.lineTo(((x + 1) * PX, (y + 1) * PX))
                pen.lineTo(((x + 1) * PX, y * PX))
                pen.closePath()


def build(name, rows, cff):
    fb = FontBuilder(1000, isTTF=not cff)
    fb.setupGlyphOrder([".notdef", "zhong"])
    fb.setupCharacterMap({0x4E2D: "zhong"})
    if cff:
        pens = {}
        for g, r in ((".notdef", []), ("zhong", rows)):
            pen = T2CharStringPen(ADV, None)
            draw(pen, r)
            pens[g] = pen.getCharString()
        fb.setupCFF("Fixture" + name, {"FullName": "Fixture " + name}, pens, {})
    else:
        glyphs = {}
        for g, r in ((".notdef", []), ("zhong", rows)):
            pen = TTGlyphPen(None)
            draw(pen, r)
            glyphs[g] = pen.glyph()
        fb.setupGlyf(glyphs)
    fb.setupHorizontalMetrics({".notdef": (ADV, 0), "zhong": (ADV, 0)})
    fb.setupHorizontalHeader(ascent=800, descent=-200)
    fb.setupNameTable({"familyName": "Fixture " + name, "styleName": "Regular"})
    fb.setupOS2(sTypoAscender=800, sTypoDescender=-200, usWinAscent=800, usWinDescent=200)
    fb.setupPost()
    return fb.font


def main():
    build("A", GLYPHS["A"], cff=False).save(OUT / "fixture.ttf")
    build("A", GLYPHS["A"], cff=True).save(OUT / "fixture.otf")
    build("A", [], cff=False).save(OUT / "blank.ttf")
    ttc = TTCollection()
    ttc.fonts = [build("A", GLYPHS["A"], cff=False), build("B", GLYPHS["B"], cff=False)]
    ttc.save(OUT / "fixture.ttc")


main()
