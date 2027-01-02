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
7. **Limits for a caller font** (2026-12-23, extended 2026-12-28). A caller can pass the font bytes of a user. A bad font gives an error, not a panic and not hundreds of MB. sfnt does not give this guarantee. `NewFonts` makes the checks a to d before sfnt parses the font, because the parser loads the glyphs of "x" and "H" when the OS/2 table is missing or has version 0 or 1.
   - a. **TrueType glyphs.** `NewFonts` reads the `glyf` table itself. It refuses a glyph above 65,536 points plus component loads, or above 7 compound levels, the limit of sfnt (`TestGlyphDepthAsSfnt`). Without this limit a font of 1.2 KB took 615 MB. A glyph with more than 64 parts costs nothing, because sfnt does not load it (`TestNewFontsGlyphEdges`). Many glyphs can have the same data, so each part also counts 8 bytes against the limit of item c.
   - b. **Glyph offsets.** The check adds a `loca` offset to the table start in 32 bits, as sfnt does. With 64 bits, an offset that wraps hid a glyph from the check, and `Text` took 1.2 GB for one rune (`TestNewFontsBoundsCompoundGlyphs`).
   - c. **Table copies.** sfnt copies the pair tables of a GPOS lookup at each use, and the `loca` and `cmap` tables for each font of a collection. `NewFonts` counts these bytes and refuses a file above 4 MiB plus 4 times its size (`TestNewFontsBoundsTableCopies`). A 482 KB collection of 256 fonts took 680 MB before. The sizes are 64-bit, because the size of a class table can wrap in sfnt on 32-bit systems. Since 2027-01-02 it also counts the glyph loads of each font for which sfnt loads "x" and "H". Before, a TrueType file of 1.9 KB with 256 fonts and one large "x" allocated 1.26 GB in total, and a CFF file of 1.7 KB allocated 132 MB. `FuzzNewFonts` had no input with many fonts, so it did not see this. 646 font files of one computer give the same result before and after.
   - d. **CFF glyphs.** sfnt limits the depth of subroutine calls to 10, but not their number. A second sfnt font reads the same data through `cffMeter`, a reader that stops at 262,144 bytes for one glyph. sfnt reads a subroutine again at each call, so this limits the work with no charstring interpreter. `NewFonts` tests the glyphs up to the first outline, and "x" and "H" for an old OS/2 table. `Text` tests each glyph before it draws it, and does not draw a glyph above the limit (`TestCFFGlyphBytes`).
   - e. **Panics.** Bad GPOS indexes make sfnt read past its buffer. `NewFonts` turns a panic into an error. A kern pair that panics has no kerning, and a glyph that panics does not draw (`TestBadKernTables`).
   - f. **Sizes.** Each advance and kern is at most 16 times the size. `Text` does not draw a glyph of a caller font that is larger than 16 times the size in one direction. A font with 1 unit per em took 210 MB for one rune before (`TestTextBoundsGlyphSize`).
   - g. **dfont.** `NewFonts` refuses a dfont file, which sfnt accepts and the checks do not read.
   - `FuzzNewFonts` starts from a font for each of these cases, and draws text with each font that `NewFonts` accepts.

## Evidence

- Unifont 16.0.04 OTF: 300 glyph draws (CJK, Vietnamese, Hangul, Thai, Cyrillic, at 16 and 32 px, under TRMNL and Inter with pens at x.0, x.5 and x.59) equal `unifont-16.0.04.hex` pixel for pixel.
- `Width` of mixed strings equals HarfBuzz 15.0.0 (uharfbuzz 0.57.0) with each run shaped alone and kern only: 6 strings with Unifont, 4 in `TestWidthMatchesHarfBuzz`.
- Limits of item 7 against 646 font files of one Linux system (2026-12-28): no font is refused that was accepted before, and the widths and the ink are the same. The largest CFF glyph reads 37,912 bytes (Noto Serif CJK Bold), and the largest use of the copy limit is 9 %.
- The CFF check parses the CFF table a second time. `NewFonts` on Unifont (57,086 CFF glyphs) takes 5.5 instead of 2.7 million instructions, 0.9 instead of 0.4 ms. A collection makes this check once for all fonts with the same glyphs: Noto Sans CJK (10 fonts) takes 9 % more instructions. A TrueType font takes 35 % less (DejaVu Sans, Inter), because the check no longer looks up the table start in a map for each glyph. The recover for each kern pair adds 5 % to `Width`.
- The fixture fonts in `screen/testdata/fonts` (`make.py`, fontTools) hold a known 5x7 bitmap as TTF, OTF and TTC, and a blank TTF.

## Consequences

- A string that the main font covers draws as before, unless it holds a default ignorable code point.
- A missing glyph in all fonts still draws nothing with the `.notdef` advance. Callers check `Has`.
- No bidi, no emoji and no bitmap (BDF, EBDT) fonts.
- Rejected on 2026-12-08: passing the glyph indices from `fontFor` to `layout`, so that a style with fallbacks also looks up each glyph once (A B B A, n = 20, core 6). `Width` with a fallback chain: 9.65 to 8.69 us (-10 %, p = 0.007, -4 % instructions). `Text` with a fallback chain: -4 %, p = 0.17, not significant. `Width` with no fallback: +1.1 % instructions. Each call gets one more allocation, and the code gets a wrapper that only tests use. The gain is about 1 us for each call of `Width`, and `Text` takes most of the time, so the change is not kept. v0.8.0 keeps the fast path for a style with no fallback (`ownStyles`).
