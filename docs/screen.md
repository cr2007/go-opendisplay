# Status screens

The `screen` package paints 1-bit status screens (800x480 with `New`, any size with `NewSize`) by the rules of the
[TRMNL framework](https://github.com/usetrmnl/trmnl-framework) 3.4.7, with no browser: the
16x16 grey tiles, border levels, dotted frames, the TRMNL pixel fonts, Inter and Inter Bold, the title bar,
value, label, description, item, progress bar, divider, the full view and the 2x2 mashup, and
dark mode. A `Style` can have a chain of fallback fonts for the glyphs that its font does not
have (`screen.NewFont` loads TTF and OTF, `screen.NewFonts` TTC and OTC; see
[ADR 16](adr/0016-font-fallback.md)). `render-demo` writes its demo board. `upload -exact` sends a PNG of pure black and
white at the panel size with no fit, resize or dither; `-state` works with it.

The demo rebuilds the framework baseline `composition-1bit.png`.
Against that Chromium screenshot thresholded at 50 percent, 0 pixel-font text pixels, 6 tile
pixels and 9 border pixels differ (`go test ./screen -run Reference -v`). The rest are in the
corners of fractional or antialiased boxes. Inter text differs (1163 px): this package draws
the default instance of the variable font, without Chromium's optical size and antialiasing.
