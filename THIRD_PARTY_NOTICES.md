# Third-party notices

go-opendisplay is a Go port. Parts of it are derived from these works.

| Work | Used for | License |
|------|----------|---------|
| [OpenDisplay/py-opendisplay](https://github.com/OpenDisplay/py-opendisplay) | Protocol client, config format, image pipeline, palettes (`palettes/files`) | MIT, Copyright (c) 2025 OpenDisplay.org |
| [OpenDisplay/epaper-dithering](https://github.com/OpenDisplay/epaper-dithering) 7.0.1 | `dither` package | MIT, Copyright (c) 2026 OpenDisplay.org |
| [OpenDisplay/opendisplay-protocol](https://github.com/OpenDisplay/opendisplay-protocol) | Wire constants in `protocol` (facts, not code) | No license file in the repository |
| [Pillow](https://github.com/python-pillow/Pillow) 13.0.0, `Resample.c`, `ImageOps` | Lanczos resize and fit geometry in `imaging` | MIT-CMU (HPND) |
| [OpenDithering](https://github.com/guysie/opendithering) `src/dithering/dbs.ts`, via epaper-dithering `dbs.rs` | Direct Binary Search refinement in `dither/dbs.go` | MIT, Copyright (c) 2026 Guy Sie |
| [CORE-MATH](https://core-math.gitlabpages.inria.fr/) `cbrt`, via Rust `compiler-builtins` (Rust port by Trevor Gross) | `dither/cbrt.go` | MIT, Copyright (c) 2021-2022 Alexei Sibidanov |
| [ARM optimized-routines](https://github.com/ARM-software/optimized-routines) `pow`, `exp` and tables | `dither/libm.go`, `dither/libm_tables.go` | MIT OR Apache-2.0 WITH LLVM-exception |
| [Go](https://go.dev) 1.27.5, `image/jpeg` | Integer steps of the block transform in `internal/fastjpeg` | BSD-3-Clause, Copyright 2009 The Go Authors |
| [usetrmnl/trmnl-framework](https://github.com/usetrmnl/trmnl-framework) v3.4.7 | Render rules, grey tiles and border art in `screen`; `screen/testdata/composition-1bit.png` | MIT, Copyright (c) 2026 TRMNL |
| TRMNL12, TRMNL16, TRMNL21 fonts (from trmnl-framework v3.4.7) | `screen/fonts` | SIL OFL 1.1, Copyright © 2026 Heavyweight Digital Type Foundry s.r.o. |
| [Inter](https://github.com/rsms/inter) Variable (from trmnl-framework v3.4.7) | `screen/fonts` | SIL OFL 1.1, Copyright 2016 The Inter Project Authors |

The `dither` package reproduces glibc's choice of these routines (FMA build) so that its
output matches the Python oracle bit for bit. No glibc source text is included.
