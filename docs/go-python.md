# Go and Python compared

go-opendisplay is a port of [py-opendisplay](https://github.com/OpenDisplay/py-opendisplay), the Python SDK. Both turn
a photo into dots of ink and send it to an e-paper display over Bluetooth. Both give identical bytes in all 12 image
cases, so this page compares only the cost: time, memory and size.

<img src="img/python-race.png" width="640" alt="One race: Go prepares the test picture in 31 ms, Python in 65 ms. Go is clearly faster in 9 of 12 races.">

## How to read the numbers

| Word | What it means | To compare |
|---|---|---|
| ms | millisecond, a thousandth of a second | a blink of the eye takes about [300 ms](https://pubmed.ncbi.nlm.nih.gov/19157026); a reaction within 100 ms [feels instant](https://www.nngroup.com/articles/response-times-3-important-limits/) |
| MB | megabyte, a million bytes | the file of the test photo has 3.7 MB |
| CPU time | the work of all processor cores, added | four cores busy for 100 ms give 400 ms |
| Peak memory | the most working memory (RAM) that the program held | |
| All cores, one core | the program can use the whole processor, or only one part of it | very small computers have one core |
| Median | the middle one of all measured times | one slow run does not move it |
| SDK | software development kit, a package of code that other programs use | the Python SDK is py-opendisplay |

An e-paper display has only a few inks. A photo must first become a pattern of dots in those inks; this is called
dithering. The cases below differ in the inks and in the way to place the dots:

- **B&W** is black and white. **Burkes, Floyd-Steinberg and Atkinson** pass the colour error of each dot on to its
  neighbours. Burkes is the default.
- **Ordered dots** use a fixed grid. **No dots** takes the nearest ink and does not dither.
- **Slow search** is direct binary search (DBS). It tries many patterns and keeps the best one.
- **Colour fitting** first moves the colours of the photo into the range of the inks.
- **Small screen** is 400x300 dots, and the slow search uses this size too. The others are 800x480, and 600x448 for
  7 inks.

**When it matters:** one upload takes about 17 seconds with either library ([measured on a display](#on-the-display)), and nearly all of that is
Bluetooth and the slow ink. The faster image work counts when one computer prepares pictures for many screens, and
in the live `preview`. On one core, Go and Python are about equal.

## Where Go is ahead, and where it must get faster

- **All cores:** Go is clearly faster in 9 of 12 cases. 3 are too close to call.
- **One core:** Go is clearly faster in 4 cases and Python in 3. 5 are too close to call.

Both programs first shrink the photo to the size of the panel, and then place the dots. The time of each step, in ms,
shows where Go loses:

| Step | All cores: Go | Python | One core: Go | Python | Result |
|---|---|---|---|---|---|
| Shrink the photo (all cases) | 11 | 19 | 32 | 18 | **Speed up on one core** |
| Place the dots: B&W, Burkes | 16 | 43 | 16 | 40 | Go is ahead |
| Place the dots: 6 inks | 31 | 47 | 30 | 44 | Go is ahead |
| Place the dots: 6 inks, colour fitting | 56 | 74 | 130 | 133 | Go is ahead on all cores, equal on one |
| Place the dots: slow search | 254 | 184 | 690 | 520 | **Speed up** |

1. **Shrink the photo.** On one core, Go needs 1.7 times as long as Python, for every picture. On all cores, Go
   divides this work and is ahead. This step is why Python is faster on one core for the small screens with 3 and 4
   inks. With Python's time for this step, Go would be ahead in 11 of 12 cases on one core (calculated, not measured).
2. **Slow search.** Go needs 1.3 times as long on one core, and 1.4 times on all cores. This method is
   optional.

[ADR 9](adr/0009-image-pipeline-parity.md) lists the earlier attempts for both steps.

<img src="img/python-work.png" width="640" alt="Bars for one core: Go shrinks the photo in 32 ms, Python in 18 ms. The slow search takes 690 and 520 ms.">

## Image preparation

Median time in ms from a decoded photo to the panel bytes. Go is v0.16.4 and Python is py-opendisplay 8.16.0.

| Case | All cores: Go | Python | Faster | One core: Go | Python | Faster |
|---|---|---|---|---|---|---|
| B&W, Burkes | 31 | 65 | Go | 55 | 64 | close |
| B&W, Floyd-Steinberg | 32 | 63 | Go | 55 | 63 | Go |
| B&W, Atkinson | 35 | 64 | Go | 55 | 68 | Go |
| B&W, ordered dots | 21 | 30 | close | 40 | 52 | Go |
| B&W, no dots | 22 | 30 | close | 42 | 46 | Go |
| 4 greys | 43 | 73 | Go | 54 | 68 | close |
| 3 inks, small screen | 24 | 36 | Go | 44 | 34 | **Python** |
| 4 inks, small screen | 26 | 35 | Go | 44 | 33 | **Python** |
| 6 inks | 49 | 74 | Go | 70 | 72 | close |
| 6 inks, colour fitting | 79 | 101 | Go | 173 | 164 | close |
| 7 inks | 45 | 59 | Go | 61 | 56 | close |
| B&W, slow search | 298 | 243 | close | 786 | 587 | **Python** |

"Close" means that the middle halves of the times overlap, or that the 95 % interval of the ratio contains 1.

<img src="img/python-second.png" width="640" alt="Small pictures, one for each picture prepared in one second: 31 with Go and 15 with Python.">

This is the default dither method. Of the 12 cases, it is the one with Go's largest lead.

## One picture from a cold start

The benchmark program starts, decodes the photo, prepares it for an 800x480 panel and stops.

| Item | Go v0.16.4 | Python 8.16.0 |
|---|---|---|
| Time | 115 ms | 490 ms |
| CPU time | 176 ms | 1328 ms |
| Peak memory | 23 MB | 83 MB |

<img src="img/python-cost.png" width="640" alt="Squares to scale: from a cold start, one picture costs Go 115 ms, 23 MB of memory and 10 MB of disk, and Python 490 ms, 83 MB and 108 MB.">

## Start, size and platforms

| Dimension | Go v0.16.4 | Python 8.16.0 | Verdict |
|---|---|---|---|
| Start-up, `--help` | 2.4 ms, 8.5 MB | 416 ms, 64 MB | Go |
| Install | one file of 10 MB | 108 MB of packages, and Python itself | Go |
| Packages from other projects (Linux) | 22 | 17 | Python |
| Platforms that need no C compiler | Linux amd64, arm64, armv7, 386, riscv64; Windows amd64, arm64 | Linux and Windows amd64, Linux arm64; some packages have no ready-made file for Linux armv7, 386, riscv64 or Windows arm64 | Go |
| macOS | a release file exists; not tested with a real display | works | Python |
| Feature scope | firmware 2.x, and 3.x SEC2 sessions and claim without a 3.0 device test ([parity table](python-parity.md)) | full, including firmware 3.0, LAN and updates | Python |

## On the display

Measured on 23 November 2026 with py-opendisplay 8.2.0, on one 800x480 mono display at about 1 m. Go and Python
alternated. These rows were not measured again with 8.16.0.

| Dimension | Go | Python 8.2.0 | Verdict |
|---|---|---|---|
| CLI upload, wall time | 15.4 s | 16.0 s with `--no-wait`; 67.0 s by default | Tie (Go by default) |
| CLI upload, CPU time | 0.20 s | 1.58 s | Go |
| CLI upload, peak memory | 43 MB | 102 MB | Go |
| CLI info, wall time | 9.4 s | 8.6 s | Tie |
| CLI info, CPU and memory | 0.02 s, 10 MB | 1.45 s, 79 MB | Go |
| BLE transfer and panel refresh | 4.2 s and 4.2 s | 4.4 s and 4.2 s | Tie (set by the link and the panel) |

The default Python CLI upload is slow for one reason. It allows 60 s for a redraw, and that allowance
also stretches a short 0.5 s wait during the pipe upload. The code of 8.16.0 still has this rule.

## Method

- One Linux computer, Go 1.27.5, Python 3.13. The versions ran in turn, with a new order in each of 6 rounds. Each
  case has 18 samples for each version and mode.
- Go is v0.16.4. Python 8.16.0 uses epaper-dithering 7.1.0.
- The times of the steps come from a separate run on the same day: 9 samples for each case and mode.
  The timer for the steps is not in the repository.
- Other programs used the computer during the runs (load average 3.5 to 8), which adds noise.
- The Python benchmark collects garbage before each timed call. The Go benchmark does not, so Go's times can include it.
- One core: `GOMAXPROCS=1` for Go, one thread for the Python libraries, both on the same core.
- The tools are in `tools/bench`. An older report with more detail, for 8.2.0, is in
  [benchmarks.md](benchmarks.md).
