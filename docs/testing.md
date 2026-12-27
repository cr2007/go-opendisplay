# How correctness is checked

`go test ./...` runs all tests that need no display. They answer these questions:

| Question | How the tests answer it |
|---|---|
| Does Go make the same bytes as the Python program? | Reference files from Python, compared byte for byte: command frames, encryption, settings, Bluetooth messages, image work, dithering and complete frames |
| Is the encryption correct? | The published examples of RFC 4493 (AES-CMAC) and RFC 3610 (AES-CCM) |
| Does an upload work when the connection is bad? | A firmware 2.x display in software: lost messages, a wrong order, missing replies, and an upload that the display ends itself |
| Does `preview` draw the correct screen? | The real program on a terminal in software, with a display in software. See below |
| Is the code safe with many goroutines? | CI runs `go test -race -short` on Linux |
| Does it work on a real display? | `go test -tags hardware -run Hardware -v .` with a display in range |

**The reference files.** `tools/oracle` is a small Python project that pins the version of the Python program. To make the
files of one area again, run `cd tools/oracle && uv run gen_<area>.py`.

**The preview tests.** They use [tuitest](https://github.com/Gaurav-Gosain/tuitest) and compare whole screens. They cover
five kinds of panel (mono, BWR, BWRY, 16 grays, seven colors), windows from 64x14 to 200x60, and truecolor, 256, 16 and
no colors. They also cover long file names, errors, the clean-up of images, and a clean exit.

**A long test.** One test compares all 2^24 colors with a slow and simple method. The normal CI job runs it. The race job
skips it.
