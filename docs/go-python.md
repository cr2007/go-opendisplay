# Go and Python compared

go-opendisplay is a port of [py-opendisplay](https://github.com/OpenDisplay/py-opendisplay), the Python SDK. Both turn
a photo into dots of ink and send it to an e-paper display over Bluetooth. Both give identical bytes in all 12 image
cases, so this page compares only the cost: time, memory and size.

<img src="img/python-race.png" width="640" alt="One race: Go prepares the test picture in 31 ms, Python in 65 ms. Go is clearly faster in 9 of 12 races.">

## How to read the numbers

| Word | What it means | To compare |
|---|---|---|
| ms | millisecond, a thousandth of a second | a blink of the eye takes about [300 ms](https://pubmed.ncbi.nlm.nih.gov/19157026); a reaction within 100 ms [feels instant](https://www.nngroup.com/articles/response-times-3-important-limits/) |
| MiB | mebibyte, about a million bytes | the file of the test photo has 3.5 MiB |
| CPU time | the work of all processor cores, added | four cores busy for 100 ms give 400 ms |
| Peak memory | the most working memory (RAM) that the program held | |
| All cores, one core | the program can use the whole processor, or only one part of it | very small computers have one core |
| Median | the middle one of all measured times | one slow run does not move it |

An e-paper display has only a few inks. A photo must first become a pattern of dots in those inks; this is called
dithering. The cases below differ in the inks and in the way to place the dots:

- **B&W** is black and white. **Burkes, Floyd-Steinberg and Atkinson** pass the colour error of each dot on to its
  neighbours. Burkes is the default.
- **Ordered dots** use a fixed grid. **No dots** takes the nearest ink and does not dither.
- **Slow search** is direct binary search (DBS). It tries many patterns and keeps the best one.
- **Colour fitting** first moves the colours of the photo into the range of the inks.
- **Small screen** is 400x300 dots, and the slow search uses this size too. The others are 800x480, and 600x448 for
  7 inks.

**When it matters:** one upload takes about 17 seconds with either library (November test), and nearly all of that is
Bluetooth and the slow ink. The faster image work counts when one computer prepares pictures for many screens, and
in the live `preview`. On one core, Go and Python are about equal.

## What changed since November

In the November report, Go and Python were each faster in 6 of 12 cases on all cores, and Python was faster in all 12 on
one core. Go then got an exact colour table, a faster error diffusion and a resize with fused passes ([ADR 9](adr/0009-image-pipeline-parity.md)).

- **All cores:** Go is clearly faster in 9 of 12 cases. 3 are too close to call.
- **One core:** Go is clearly faster in 4 cases and Python in 3. 5 are too close to call.
- **Not faster:** the slow search takes the same time as in November. Python is ahead there.
- **Bigger:** the CLI is 9.8 MiB (4.7 MiB in November) and has 22 third-party modules (2 in November). 18 of
  them are for `preview`.

<img src="img/python-line.png" width="640" alt="Bars: the standard setting takes 31 ms now and 62 ms in November. The slow method did not get faster.">

## Image preparation

Median time in ms from a decoded photo to the panel bytes. Python is py-opendisplay 8.16.0.

| Case | All cores: Go, Nov | Go, now | Python | Faster | One core: Go, Nov | Go, now | Python | Faster |
|---|---|---|---|---|---|---|---|---|
| B&W, Burkes | 62 | 31 | 65 | Go | 81 | 55 | 64 | close |
| B&W, Floyd-Steinberg | 57 | 32 | 63 | Go | 74 | 55 | 63 | Go |
| B&W, Atkinson | 71 | 35 | 64 | Go | 85 | 55 | 68 | Go |
| B&W, ordered dots | 61 | 21 | 30 | close | 75 | 40 | 52 | Go |
| B&W, no dots | 58 | 22 | 30 | close | 78 | 42 | 46 | Go |
| 4 greys | 56 | 43 | 73 | Go | 72 | 54 | 68 | close |
| 3 inks, small screen | 31 | 24 | 36 | Go | 52 | 44 | 34 | Python |
| 4 inks, small screen | 37 | 26 | 35 | Go | 53 | 44 | 33 | Python |
| 6 inks | 100 | 49 | 74 | Go | 113 | 70 | 72 | close |
| 6 inks, colour fitting | 160 | 79 | 101 | Go | 456 | 173 | 164 | close |
| 7 inks | 73 | 45 | 59 | Go | 89 | 61 | 56 | close |
| B&W, slow search | 288 | 298 | 243 | close | 776 | 786 | 587 | Python |

"Close" means that the middle halves of the times overlap, or that the 95 % interval of the ratio contains 1.

<img src="img/python-second.png" width="640" alt="Small pictures, one for each picture prepared in one second: 31 with Go and 15 with Python.">

This is the default dither method. Of the 12 cases, it is the one with Go's largest lead.

## One picture from a cold start

The benchmark program starts, decodes the photo, prepares it for an 800x480 panel and stops.

| Item | Go, Nov | Go, now | Python 8.16.0 |
|---|---|---|---|
| Time | 140 ms | 115 ms | 490 ms |
| CPU time | 200 ms | 176 ms | 1328 ms |
| Peak memory | 38 MiB | 22 MiB | 79 MiB |

<img src="img/python-cost.png" width="640" alt="Squares to scale: from a cold start, one picture costs Go 115 ms, 22 MiB of memory and 10 MiB of disk, and Python 490 ms, 79 MiB and 103 MiB.">

## Start, size and platforms

| Dimension | Go v0.16.4 | Python 8.16.0 | Verdict |
|---|---|---|---|
| Start-up, `--help` | 2.4 ms, 8.1 MiB | 416 ms, 61 MiB | Go |
| Install | one static binary, 9.8 MiB stripped | 103 MiB venv plus a Python 3.13 runtime | Go |
| Third-party dependencies (Linux) | 22 | 17 | Python |
| Platforms without a compiler | Linux amd64, arm64, armv7, 386, riscv64; Windows amd64, arm64 | some packages have no wheel for Linux armv7, 386, riscv64 or Windows arm64 | Go |
| macOS | needs a cgo build on a Mac (not tested) | works | Python |
| Feature scope | firmware 2.x, and 3.x SEC2 sessions and claim without a 3.0 device test ([parity table](python-parity.md)) | full, including firmware 3.0, LAN and updates | Python |

## On the display

Measured on 23 November 2026 with py-opendisplay 8.2.0, on one 800x480 mono display at about 1 m. Go and Python
alternated. These rows were not measured again in December.

| Dimension | Go | Python 8.2.0 | Verdict |
|---|---|---|---|
| CLI upload, wall time | 15.4 s | 16.0 s with `--no-wait`; 67.0 s by default | Tie (Go by default) |
| CLI upload, CPU time | 0.20 s | 1.58 s | Go |
| CLI upload, peak memory | 41 MiB | 97 MiB | Go |
| CLI info, wall time | 9.4 s | 8.6 s | Tie |
| CLI info, CPU and memory | 0.02 s, 9.7 MiB | 1.45 s, 75 MiB | Go |
| BLE transfer and panel refresh | 4.2 s and 4.2 s | 4.4 s and 4.2 s | Tie (set by the link and the panel) |

The default Python CLI upload is slow for one reason. It allows 60 s for a redraw, and that allowance
also stretches a short 0.5 s wait during the pipe upload. The code of 8.16.0 still has this rule.

## Method

- One Linux computer, Go 1.27.5, Python 3.13. The versions ran in turn, with a new order in each of 6 rounds. Each
  case has 18 samples for each version and mode.
- Go in November is 28d3d81. Go now is v0.16.4. Python 8.16.0 uses epaper-dithering 7.1.0.
- Other programs used the computer during the runs (load average 3.5 to 8), which adds noise.
- The Python benchmark collects garbage before each timed call. The Go benchmark does not, so Go's times can include it.
- One core: `GOMAXPROCS=1` for Go, one thread for the Python libraries, both on the same core.
- The tools are in `tools/bench`. The full tables of November, the method and the caveats are in
  [benchmarks.md](benchmarks.md).
