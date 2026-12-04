# 14. TRMNL screen rendering

- Status: accepted
- Date: 2026-12-04

## Context

Package `screen` draws TRMNL framework layouts in 1 bit, without a browser. The reference is the Chromium baseline `test/visual/__screenshots__/linux/compositions.spec/composition-1bit.png` of trmnl-framework v3.4.7. It is not strict 1 bit (Inter text has antialiasing), so the test thresholds it at 50 % luma.

## Decision

1. **Assets from the framework.** The grey tiles come from `$dither-tile-assets` in `config/_tokens_colors_generated.scss`: one uint16 per row, bit 15 is x=0, a set bit is black. The border art of levels 2 to 6 comes from `$border-level-lines-1bit` and the mixin in `base/_screen-mode-vars.scss`; level 1 is solid black and level 7 solid white. The fonts come from `public/fonts` (SIL OFL 1.1, see `screen/fonts`).
2. **The 50 % rule.** The browser antialiases. In 1 bit, a pixel is ink when the shape covers at least 50 % of it. Rounded corners count coverage on a 16 x 16 grid of samples, in integers. Glyphs use alpha >= 128. A pixel font at its design size on whole pixels has coverage of 0 or 100 %, so the rule changes nothing for it.
3. **CSS facts.** A title bar is TRMNL16 Bold with 1 px top padding, centred, with the contrast stroke. `.description` has 1 px top padding in an item. `.content` hides its overflow, so descenders below the last line box clip. The progress bar background paints under the border, with its tile from the padding box.

## Consequences

- A new framework version means new assets and a new reference image.
