# 16. Font fallback in package screen

- Status: accepted
- Date: 2026-12-07

## Context

Pane names and agent messages hold CJK, Vietnamese (U+1EB7), Cyrillic and invisible format characters. The TRMNL pixel fonts do not have these glyphs. Before v0.7.0 a missing glyph drew nothing. It still took the 7 px advance of `.notdef` (TRMNL12). A ZWJ, LRM or VS16 also left a 7 px gap, and a soft hyphen drew a dash. Callers such as stillboard embed an extra OFL pixel font (Fusion Pixel 12 px TTF, GNU Unifont OTF).

## Decision

1. **`Style.Fallback`, per cluster.** A base rune and the combining marks (category M) after it use the first of `Font` and the fallbacks that has them all. With none, each rune takes its own. TRMNL has U+0301 but not "Ж", so without this rule a mark and its base come from two fonts. There is no shaping and no GPOS mark positioning.
2. **Default ignorable code points draw with no width and no ink**, also when the font maps them, as HarfBuzz does. The set is `Default_Ignorable_Code_Point`, derived from package `unicode` as in `DerivedCoreProperties.txt`. A test sweeps all code points against the Unicode 17.0.0 file in `screen/testdata`. `Has` is true for these runes.
3. **A fallback glyph starts on a whole px.** Thresholding at alpha 128 keeps 1-bit output, but a pen at x.5 gives both columns alpha 128. Inter 11 px "h" ends at x.5 and doubled each column of the fixture glyph. "t" (x.59) moved one column.
4. **Kerning only inside one style.** A kern pair look-up with glyph indices of two fonts is noise: "ЀA" (Inter, then TRMNL12) lost 1 px.
5. **`NewFonts` and `NewFont`** parse TTF and OTF (TrueType or CFF outlines) and TTC or OTC collections. They refuse WOFF and WOFF2, and a font with no glyph outlines. golang.org/x/image/font/sfnt v0.48.0 parses a CBDT colour font with empty glyphs: Noto Color Emoji loaded, `Has` was true and nothing drew. The Fusion Pixel OTF fails in sfnt ("invalid CFF table"); its TTF works.
6. **`FakeBold`** draws each glyph again 1 px to the right, with the same advance, so `Width` stays the advance of `Text`. stillboard uses it for CJK behind TRMNL21 Bold.
7. **Limits for a caller font** (2026-12-23). A 1.2 KB font with nested compound glyphs made `NewFonts` allocate 615 MB, and a font with 1 unit per em made `Text` allocate 210 MB for one rune. sfnt limits the compound depth, not the total expansion. `NewFonts` reads the `glyf` table itself: it refuses a glyph above 65,536 points plus component loads, or above 7 compound levels, the limit of sfnt (`TestGlyphDepthAsSfnt`; it was 8 until 2026-12-28, and the check missed deep glyphs whose parts come first in the file). Each advance and kern is at most 16 times the size. `Text` does not draw a glyph of a caller font that is larger than 16 times the size in one direction. It refuses a dfont file, which sfnt accepts and the walk does not read. A CFF font has no total limit on subroutine calls (`TestNewFontsBoundsCompoundGlyphs`, `TestTextBoundsGlyphSize`).

## Evidence

- Unifont 16.0.04 OTF: 300 glyph draws (CJK, Vietnamese, Hangul, Thai, Cyrillic, at 16 and 32 px, under TRMNL and Inter with pens at x.0, x.5 and x.59) equal `unifont-16.0.04.hex` pixel for pixel.
- `Width` of mixed strings equals HarfBuzz 15.0.0 (uharfbuzz 0.57.0) with each run shaped alone and kern only: 6 strings with Unifont, 4 in `TestWidthMatchesHarfBuzz`.
- The fixture fonts in `screen/testdata/fonts` (`make.py`, fontTools) hold a known 5x7 bitmap as TTF, OTF and TTC, and a blank TTF.

## Consequences

- A string that the main font covers draws as before, unless it holds a default ignorable code point.
- A missing glyph in all fonts still draws nothing with the `.notdef` advance. Callers check `Has`.
- No bidi, no emoji and no bitmap (BDF, EBDT) fonts.
- Rejected on 2026-12-08: passing the glyph indices from `fontFor` to `layout`, so that a style with fallbacks also looks up each glyph once (A B B A, n = 20, core 6). `Width` with a fallback chain: 9.65 to 8.69 us (-10 %, p = 0.007, -4 % instructions). `Text` with a fallback chain: -4 %, p = 0.17, not significant. `Width` with no fallback: +1.1 % instructions. Each call gets one more allocation, and the code gets a wrapper that only tests use. The gain is about 1 us for each call of `Width`, and `Text` takes most of the time, so the change is not kept. v0.8.0 keeps the fast path for a style with no fallback (`ownStyles`).
