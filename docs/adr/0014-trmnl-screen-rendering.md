# 14. TRMNL screen rendering

- Status: accepted
- Date: 2026-12-04

## Context

Package `screen` draws TRMNL framework layouts in 1 bit, without a browser. The reference is the Chromium baseline `test/visual/__screenshots__/linux/compositions.spec/composition-1bit.png` of trmnl-framework v3.4.7. It is not strict 1 bit (Inter text has antialiasing), so the test thresholds it at 50 % luma.

## Decision

1. **Assets from the framework.** The grey tiles come from `$dither-tile-assets` in `config/_tokens_colors_generated.scss`: one uint16 per row, bit 15 is x=0, a set bit is black. The border art of levels 2 to 6 comes from `$border-level-lines-1bit` and the mixin in `base/_screen-mode-vars.scss`; level 1 is solid black and level 7 solid white. The fonts come from `public/fonts` (SIL OFL 1.1, see `screen/fonts`). `InterBold` is a static instance (`wght` 700, `opsz` 14) of the framework `Inter.ttf`, because `golang.org/x/image` reads no variation axes. It has the same source and version as `Inter`, and it is smaller than the static file of an Inter release.
2. **The 50 % rule.** The browser antialiases. In 1 bit, a pixel is ink when the shape covers at least 50 % of it. Rounded corners count coverage on a 16 x 16 grid of samples, in integers. Glyphs use alpha >= 128. A pixel font at its design size on whole pixels has coverage of 0 or 100 %, so the rule changes nothing for it. Fills and strokes take one x range per row (`span`): coverage grows toward the corner centre, so a search by halves finds the left edge, and the right corner is its mirror (`TestSpanMatchesInRounded`, `TestStrokeMatchesOracle`).
3. **CSS facts.** A title bar is TRMNL16 Bold with 1 px top padding, centred, with the contrast stroke. `.description` has 1 px top padding in an item. `.content` hides its overflow, so descenders below the last line box clip. The progress bar background paints under the border, with its tile from the padding box. `.label--small` has 1 px padding above and below, so `LabelSmall` has a 14 px line box.
4. **Small canvas.** `NewSize` does not scale fonts, spacing or title bar heights: the framework has no screen this small, and no caller asks for a scale. A caller selects smaller styles for `Text`. The limits in the `NewSize` doc follow from the fixed sizes (`TestSmallCanvasLimits`); `screen/testdata/small-296x128.png` shows a layout that fits (`TestSmallCanvasGolden`).

## Consequences

- A new framework version means new assets and a new reference image.

## Speed

Measured A B B A on core 6, 10 runs each. Kept: row spans in `paint` (Demo 6.12 ms to 3.34 ms) and a style index in `layout` (Width -7.5 % time, -55 % bytes). A frame costs about 0.06 % of a BLE send, so no further work is needed.

1. **Rejected: a slice of faces in `raster`.** It replaced a map by a 4-entry array. BenchmarkText: 113.3 us to 111.7 us (p=0.80), 24 allocs both, instructions -0.35 %. The Go compiler keeps the small map on the stack already.
2. **Rejected: an array for `levelArt`.** It replaced a map lookup per `Rule` call. BenchmarkDemo: 3.395 ms to 3.312 ms (p=0.075), allocs 300 both, instructions +0.17 %. One lookup per call is too small to see.
