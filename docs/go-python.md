# Go and Python compared

Measured on 2026-11-23 on one computer against one 800x480 mono display at about 1 m, Go and Python alternating.
Every verdict comes from medians with IQRs. A tie means the IQRs overlap. Output bytes are identical in all cases.
Full tables, method and caveats: [benchmarks.md](benchmarks.md).

| Dimension | Go | Python 8.2.0 | Verdict |
|---|---|---|---|
| Start-up, `--help` | 1.6 ms, 6.5 MiB | 435 ms, 73 MiB | Go |
| CLI upload, wall time | 15.4 s | 16.0 s with `--no-wait`; 67.0 s by default | Tie (Go by default) |
| CLI upload, CPU time | 0.20 s | 1.58 s | Go |
| CLI upload, peak memory | 41 MiB | 97 MiB | Go |
| CLI info, wall time | 9.4 s | 8.6 s | Tie |
| CLI info, CPU and memory | 0.02 s, 9.7 MiB | 1.45 s, 75 MiB | Go |
| BLE transfer and panel refresh | 4.2 s and 4.2 s | 4.4 s and 4.2 s | Tie (set by the link and the panel) |
| Image prepare, 8 threads | faster in 6 of 12 cases | faster in 6 of 12 cases | Mixed |
| Image prepare, 1 thread | slower in all 12 cases | faster, 1.2x to 2.8x | Python |
| Install | one static binary, 4.7 MiB stripped | 97 MiB venv plus a Python 3.13 runtime | Go |
| Third-party dependencies (Linux) | 2 on 2026-11-23; the current CLI has 22 modules, mainly for `preview` | 17 | Go on 2026-11-23 |
| Platforms without a compiler | Linux amd64, arm64, armv7, 386, riscv64; Windows amd64, arm64 | no armv7 or Windows arm64 wheels | Go |
| macOS | needs a cgo build on a Mac (not tested) | works | Python |
| Feature scope | firmware 2.x, and 3.x SEC2 sessions and claim without a 3.0 device test ([parity table](python-parity.md)) | full, including firmware 3.0, LAN and updates | Python |

The default Python CLI upload is slow for one reason. It allows 60 s for a redraw, and that allowance
also stretches a short 0.5 s wait during the pipe upload.
