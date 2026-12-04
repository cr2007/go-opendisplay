# 9. Image pipeline: same bytes as the references

- Status: accepted
- Date: 2026-12-04

## Context

The image pipeline must give the same panel bytes as py-opendisplay. Its references are Pillow 13.0.0 (resize and fit), the Rust core of epaper-dithering 7.0.1 (dither), LittleCMS through Pillow `ImageCms` (ICC), and glibc 2.43 on x86-64 with FMA (`pow`, `exp`). The golden tests compare bytes, so one rounding step that differs breaks them. Licences: `THIRD_PARTY_NOTICES.md`.

## Decision

### Floating point

1. **No fused multiply-add.** On arm64 the Go compiler fuses `x*y+z` into one FMA, with one rounding instead of two. Each product that feeds an add is wrapped in `float64(...)`, which stops the fusion (`dither/color.go`, `dither/cbrt.go`, `imaging/source.go` `coeffs`). Where the reference does use an FMA, the code calls `math.FMA`. The check after a change: `GOARCH=arm64 go build -gcflags=-S ./dither | grep -E 'FMADD|FMSUB|FNMADD|FNMSUB'` must show only explicit `math.FMA`.
2. **Constant expressions.** Rust rounds constant expressions step by step, but Go folds them with exact arithmetic. Such values are variables (`gamutLo` and the values next to it), and `radToDeg` is the literal that Rust `f64::to_degrees` multiplies by.
3. **Rust semantics.** `clamp` passes NaN through, as Rust `f64::clamp` does. `rustMin` and `rustMax` ignore NaN, as `f64::min` and `f64::max` do. `toByte` is Rust `v.round() as u8`: round half away from zero, saturate, NaN to 0.
4. **libm.** The Rust core calls the system libm for `pow` and `exp`, so `dither/libm.go` ports glibc 2.43 exactly. glibc uses the ARM optimized-routines code (`e_pow.c`, `e_exp.c`) and picks its FMA build on a CPU with FMA, where GCC contracts `a*b+c`. `math.FMA` marks each contracted step; `float64(...)` marks each step that GCC rounds separately. The cube root comes from Rust compiler-builtins: `libmCbrt` ports the correctly rounded CORE-MATH `cbrt`, round to nearest only. The test values come from glibc through ctypes; `powHardVectors` are inputs where glibc is not correctly rounded. Only the inputs that the dither uses are ported: `expCore` has no glibc special cases for |x| >= 512 or for results below 2^-738, and `libmPow` uses Go for zero, negative, subnormal or non-finite x and for tiny or huge y. For the cases that the dither does hit (0 and 1), glibc gives the same exact results.

### Dither

5. **Ports.** `dither/color.go` ports `color_space.rs`, `lab.rs` and `color_space_lab.rs` (`wab` is WAB there). `dither/tone.go` ports `tone_map.rs` and `anchor.rs`. `dither/dbs.go` ports `dbs.rs`, which comes from OpenDithering `dbs.ts`; its CSF decay constants are those of Kolpatzik and Bouman. `toRGB` puts alpha on white, as `composite.rs` does.
6. **Frozen tables.** The Dizzy traversal tables are frozen: a change changes every image of that mode. At the last pixel every neighbour is done, so the error is dropped, as in Rust.
7. **Parallel, same result.** Each pixel step maps one pixel, so chunks run in parallel. DBS rows are independent, and each sum keeps its serial order. The tiles of one checkerboard phase touch disjoint areas, so they run in parallel on the shared buffers (Rust uses private copies); the phases stay in order.
8. **Speed with the same result.** `matchCache` keeps the nearest palette index of recent sRGB bytes. The match is a pure function of the three bytes, so a hit is exact and skips three cube roots; a new key replaces the old one. An opaque RGBA pixel converts to itself, which skips `At` and its allocation. Slices of the same length as the kernel row let the compiler drop bounds checks.

### Resize and source

9. **Pillow geometry.** `pad` is `ImageOps.pad(img, size, LANCZOS, color=white)`: contain, then center. Pillow pastes an empty image at that point. `cover` is `ImageOps.fit(img, size, LANCZOS)` with bleed 0 and center (0.5, 0.5); Pillow parses the box as C float. `resize` is `Image.resize(size, LANCZOS, box)` for RGB (`_imaging.c` `_resize_impl`, `libImaging/Resample.c`). An integer box of the output size makes Pillow crop, not resample. `coeffs` is `precompute_coeffs` plus `normalize_coeffs_8bpc`. `overWhite` is one channel of `ImagingAlphaComposite` on opaque white.
10. **Parallel resize.** Each output byte is an integer sum of the same terms as in Pillow, so the row split and the order of the sum do not change it. Each worker has one accumulator row and reads the source rows in order.
11. **No copy.** An opaque RGBA image at the origin is already normal: `Normalize` keeps it, and no later step writes to it (`TestNormalizeKeepsOpaqueRGBA`). `BoundingRect` builds its rectangle by hand, because `image.Rect` would swap an empty start box.
12. **zlib.** `imaging/zlib.go` is a hash-chain matcher with lazy evaluation, as zlib `deflate_slow`, so it gives the same stream as Python.

### ICC

13. **Head only.** PNG keeps the profile in iCCP before the first IDAT, and JPEG keeps it in APP2 before the scan. The CLI gives the reader only the head of the file (`profileHeadBytes`), so a large file is not held in memory. A head that ends inside the pixel data has no profile and is no error (`TestExtractPNGHeadCutInPixels`, `TestDecodeImageProfileFromHead`, property P6). `fromPNG` reads the chunk before the length check for this reason.
14. **As py-opendisplay.** The CLI puts transparency on white, then converts (`applyProfile`). It ignores a profile that is not RGB. A profile never fails an upload: an unsupported one leaves the pixels and prints one warning. `describesSRGB` is the test of py-opendisplay: the description holds "srgb" in any case; without the NUL bytes it reads both a v2 desc and a v4 mluc text. The name decides, not the colorants: a wide-gamut profile with "sRGB" in its name is not converted, as in py-opendisplay. Parity wins here (`TestIsSRGB`).
15. **As LittleCMS.** `curve` evaluates a curv or para tag (ICC.1:2022, 10.6 and 10.18). LittleCMS interpolates a table with 16-bit integers (`cmsintrp.c`, `LinLerp1D`), and so does this code. `xyzToSRGB` inverts the colorants of the LittleCMS sRGB profile as doubles in memory: Rec. 709 primaries, D65 white at x 0.3127 y 0.3290, Bradford to D50. The s15Fixed16 values of a saved profile change 0.5 % of the codes. `TestSRGBMatrix` derives the numbers. The parity test uses Pillow with NOOPTIMIZE: with the default flags lcms rounds in 8-bit fixed point, which is one code off float math.

### Panel tables

16. **From the firmware.** `panels4Gray` holds the panel IC types of firmware `mapEpd` that support 4-gray: 0x0008 EP295_128x296_4GRAY, 0x0015 EP75_800x480_4GRAY, 0x0016 EP75_800x480_4GRAY_V2, 0x0018 EP29_128x296_4GRAY, 0x0028 EP426_800x480_4GRAY, 0x002F EP29Z_128x296_4GRAY, 0x0031 EP213Z_122x250_4GRAY, 0x003C EP75_800x480_4GRAY_GEN2, 0x0048 EP368_792x528_4GRAY, and 0x0043, 0x0044, 0x0046, 0x004C. `Gray4Codes` uses bb_epaper `u8Colors_4gray_v2` for 0x0028 and 0x0048, else `u8Colors_4gray`. `BWRYCodes` uses `u8Colors_4clr_v2` except for 0x001D. `bwgbryLUT` maps Spectra 6 palette indices to firmware values; value 4 is not used. Panel 66 (T133A01, 13.3" Spectra 6) with scheme 8 uses the 7.3" measurement, as py-opendisplay does, until it is measured upstream (`TestGolden` in `palettes`).
17. **Empty ink name.** `LoadPalette` refuses an empty ink name, which the Rust core accepts, because this port uses "" for "no ink". No palette file has one (`TestLoadPaletteErrors`).

## Consequences

- A change to float code needs the arm64 FMA check and the golden tests.
- A new reference version means new goldens from `tools/oracle`.
