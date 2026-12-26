# How correctness is checked

- Golden tests against the Python reference, pinned in `tools/oracle` (a uv project).
  Regenerate with `cd tools/oracle && uv run gen_<area>.py`.
  Protocol frames, session crypto, config, advertisements, imaging, dithering and the full
  `prepare_image` pipeline match byte for byte.
- AES-CMAC and AES-CCM checked against RFC 4493 and RFC 3610 vectors.
- A fake 2.x firmware in the tests: auth, AES-CCM frames, direct write, and the pipe with
  SACKs, gap ACKs, reordering, lost frames and auto-complete.
- Terminal tests of `preview` with [tuitest](https://github.com/Gaurav-Gosain/tuitest): the real
  program on a pseudo-terminal with a fake display. Golden screens cover five colour schemes (mono, BWR, BWRY, 16 grays, seven colors),
  window sizes from 64x14 to 200x60, and truecolor, 256, 16 and no colour. Worst-case file names,
  errors and windows, kitty image clean-up and clean exits are checked too.
- CI runs `go test -race -short` on Linux too. It skips the matcher test of all 2^24 colours,
  which the normal test job runs.
- Hardware e2e: `OPENDISPLAY_DEVICE=<mac> go test -tags hardware -run Hardware -v .`
