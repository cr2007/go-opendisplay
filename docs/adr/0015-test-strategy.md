# 15. Test strategy

- Status: accepted
- Date: 2026-12-04

## Context

The client must give the same bytes as py-opendisplay and must work on hardware that the CI does not have. Each test kind below answers one of those needs.

## Decision

### Goldens from the reference

1. **Oracle scripts.** `tools/oracle` runs py-opendisplay and writes the goldens: `gen_advert.py` (py-opendisplay 8.16.0) for adverts and payloads, `gen_prepare.py` and `gen_preview.py` for `prepare_image` and `preview_image`, `gen_protocol.py` for frames (multi-part results joined with `|`), `gen_crypto.py` for the 2.x session, and `gen_icc.py` for ICC (LittleCMS through Pillow `ImageCms`). `WRITE_GO_Z=1` writes `imaging/testdata/zlib/*.go.z` for `uv run gen_imaging.py --verify`. `BenchmarkPrepare` uses the case names of the Python benchmark.
2. **ICC profiles.** The test profiles are built in code, so no profile of unclear licence enters the repository. `icc/testdata/*.icc` holds the same bytes for the oracle; `WRITE_ICC=1` writes them, and `TestProfileFiles` checks them.
3. **Standards.** `internal/aesmode` uses the vectors of RFC 4493 section 4 (CMAC) and RFC 3610 packet vector 1 (CCM). SEC2 uses the py-opendisplay vectors (ADR 3).
3b. **Random inputs.** `go test -tags oracle -run Diff ./...` starts `tools/oracle/diff_worker.py` with uv and compares random cases with py-opendisplay: `Prepare`, the advert, config, payload and frame builders, and `Compress` against a zlib inflater that reads one byte at a time, so it keeps the 9-bit window. A single `zlib.decompress` call reads back-references from its whole output and does not check the window. The `oracle` job runs them in CI since 2026-12-31 (item 18).
3c. **Same bytes on arm64.** `TestNoImplicitFMA` builds `dither` and `imaging` for arm64 and fails on a fused multiply-add whose line does not call `math.FMA`.
3d. **Fast paths.** A fast path keeps a test against the plain code that it replaces: `TestMatcherAllColors` checks all 2^24 colours of each palette file, `TestGatherOrderMatchesScatter` checks the order of each error sum, and `FuzzMatcherRandomPalette`, `FuzzMatcherLinearInput`, `FuzzGatherMatchesScatter` and `FuzzSnapMaskMatchesScan` check random inputs, and `TestRoundByteMatchesRound` checks each rounding boundary. With `boundSlack` set to -1e-3, `TestMatcherAllColors` finds 8 wrong colours of bwr, so it can see a wrong bound.

### Fake firmware

4. `fakefw_test.go` and `fakesec2_test.go` follow the firmware rules of ADR 2, 3, 6 and 7, so the unit tests run the real client code against them.
4b. **Shared rules.** `internal/fwsim` holds the rules of firmware 2.27.1 that the three fakes share: `fakefw_test.go`, `opendisplaytest` and `fakeDisplay` in `cmd/opendisplay`. A test of the fake checks each rule on the wire. The root fake and `opendisplaytest` also share `fwsim.SEC2`, the SEC2 layer of a claimed 3.x display (ADR 3); its wire code is `internal/sec2wire`, which the client uses too, so `testdata/sec2_vectors.json` checks it. Sources are in `src/display_service.cpp` and `src/communication.cpp`:
   - The 0x80 START reply sets flags bit 0 (selective repeat), and bit 1 for a partial START (line 2973).
   - A failed refresh clears the etag when the END has one or the upload is partial, else it keeps the old etag (lines 2590 to 2603 and 3139 to 3148; firmware 3.5.0 `od_xfer_direct.c` lines 296 to 300).
   - The ACK of a config write, config chunk, config clear or buzzer command has 4 bytes (`communication.cpp` line 587, `buzzer_control.cpp` line 357). A chunk with no open write, an empty chunk and a chunk after number 20 get `FF 42 00 00` (`communication.cpp` lines 620 to 641). A pipe DATA NACK has 8 bytes and the code 02, 03 or 04 (line 2735).
   - The 0x40 reply has frames of at most 100 bytes (`communication.cpp` lines 504 to 540). A display with no config, also after a config clear, sends `FF 40 00 00` (lines 549 to 552).
   - A START gets NACK 03 for a wrong total size, 06 for a partial START on a colour panel, 05 for a wrong etag and 07 for a rectangle that is empty, not byte aligned or out of the panel. A refused partial START clears the etag (lines 2849 to 2907). A DATA frame out of the window on both sides gets 04, and a frame over 248 bytes gets 03. Each NACK ends the upload (lines 3001 to 3090). A compressed direct START with a wrong size gets `FF 70` (line 2280).
   - An unknown opcode gets no reply (`communication.cpp` line 923). An END with no direct upload gets no reply (line 2503), and a direct DATA frame neither (line 2424). An END with no open pipe, after a data NACK or with missing bytes gets `FF 82` (lines 3095 to 3167).
   - The last 0x71 of an uncompressed direct write ends the write: the display sends `00 72`, then `00 73` after a full refresh with no etag (line 2457). `fakeFW.autoEnd` and `opendisplaytest` do this, and `TestDirectWriteEndsAtTheLastChunk` covers the client branch.
   - A 0x44 manufacturer data read on a display without encryption gets `00 44` and the 16-byte record (`communication.cpp` lines 428 to 437, docs/research.md line 378). The fakes send `fwsim.MSD`, which has no battery value. Before 2026-12-23, `opendisplaytest` sent no reply, so each `info` on the fake BlueZ waited 5 s for the time limit.
   - The last frame of a config write saves the config, and the save ends a 2.x session before its ACK (`communication.cpp` lines 593 to 597 and 648 to 652, ADR 10 item 3). `fwsim.ConfigWrite` finds that frame. The root fake ends its session there, and a config with no key or a config clear turns its encryption off (ADR 10 item 3), and `opendisplaytest` stores the config. The table plays no session, so `FuzzFakesMatchFirmware` counts the saves of the root fake (rule R18).
4c. **Limits of the fakes.** The size and bounds rules need the panel size. `opendisplaytest` takes it from the first display of its config, and `fakeFW.panel` is 800 x 480 mono. With no display, these rules do not apply. `opendisplaytest` does not inflate zlib data and does not check an END that comes early. `opendisplaytest` has no encryption until `Display.SetKey` or `Display.ClaimMode`. In claim mode it takes a claim (0x0055) and shows its code in `Display.ClaimCode`, so CLI tests reach the confirm step of `opendisplay claim` (`TestClaimSavesTheKeyOfTheDisplay`, `TestClaimRefusedConfirmKeepsTheSavedKey`). The key of each claim comes from a counter, and rotate always gives the same new key. Its SEC2 has no button claim (ACCEPT_PENDING), no 2.x session and no session expiry. `fakeDisplay` in `cmd/opendisplay` stays a small direct write fake: the CLI tests need its counters (config reads, buzzer steps, written config, reboots, the image bytes and a hook on START), and `opendisplaytest` would need all of them as public API.

4d. **A fake BlueZ (2026-12-20).** `internal/bluezsim` runs a private D-Bus daemon with a fake `org.bluez` and the `opendisplaytest` display behind it. The test binary runs as the real CLI (`OD_CLI`) and finds the fake through `DBUS_SYSTEM_BUS_ADDRESS`. So the scan, connect and GATT code runs in CI, and several processes can compete.
   - `TestManyProcessesShareTheDisplay` starts serve and buzz at random, stops some of them with Ctrl-C or kill, and checks the rules of `spec/tla/Link.tla` on the D-Bus events: one scan at a time, one user at a time, and a clear text for each failed call. On the code before 927c70e it fails at once. 300 runs passed on 2026-12-20 (`OD_SEEDS=300`, about 3 minutes).
   - The events come from D-Bus, not from log code in the CLI. A kill frees the device lock before D-Bus reports the end of the process, so the check takes the kill itself as the end.
   - Limits: no radio, no pairing, no real timing of BlueZ, and no encryption.
4e. **Models.** `spec/tla` holds the TLA+ models. `check.sh` compares each config with its expected result, and each config that passes with its exact count of states, in some minutes. The `proofs` job runs both scripts in CI (item 19). Run them by hand after a change to a rule that a model holds. `trace.sh` records runs of the real CLI on the fake BlueZ, and TLC checks that each one is a run of `Link.tla` (`LinkTrace.tla`). A damaged copy of each run must be refused. On 2026-12-20 it allowed 30 of 30 runs and refused 27 of 27 damaged copies, and it refused runs of the code before 927c70e. A broken rule counts as a fault only when a Go test shows it too.
4f. **Proofs (2026-12-27).** `spec/lean` holds Lean proofs of rules that must hold for all sizes and orders. Each file follows a Go function step by step and writes a table. A Go test runs the real function on each row and compares the full result, so a change that leaves the model fails in CI. `check.sh` checks the proofs, in CI in the `proofs` job since 2026-12-31 (item 18).

| Proof | Rule | Go test |
|---|---|---|
| `Pipe.lean` | A chunk that the client marks as done is on the display (ADR 6). | `TestAckedIndexesMatchesLean` |
| `Pitch.lean` | A frequency gives the nearest buzzer pitch (ADR 11). | `TestHzToIndexMatchesLean` |
| `ConfigRead.lean` | A config read gives the config of the display or an error, in any order and with repeats and losses (ADR 10). | `TestConfigReaderMatchesLean` |
| `Nonce.lean` | No key seals two frames with one nonce (ADR 2 and 3). | `TestNoncesMatchLean` |

A rule gets a proof only when its break does real harm and a Go loop cannot run all cases. A config write has only 4000 sizes, so `TestConfigWriteAtEachSize` runs them all.

### Property tests

5. One fuzz property per bug class. A property counts only when it fails on the parent of its fix commit and passes on main.

| Id | Test | Property | Bug |
|----|------|----------|-----|
| P1 | `FuzzConfigReaderAnyOrder` | A config cut into chunks of any size, read in any order, comes back whole. | a9ef4d2, f132767 |
| P1b | `FuzzConfigReaderStrayChunk` | Stray chunks after the last one may be refused, but never give another config. | a9ef4d2 |
| P2 | `FuzzFramesSplit` | A melody played once splits into frames of at most n steps and 30 s, and the frames join to the melody. | d4d8d29 |
| P3 | `FuzzSessionOpen` | A reply is accepted only with a valid tag, the session id, and a counter above all accepted ones; a refusal changes nothing. | 929e60d |
| P4 | `FuzzPreviewFits` | Every preview line fits the window, and the key facts stay on screen. | ab7c2e9, e1e79f9 |
| P5 | `FuzzSecretsRedacted` | No `fmt` verb but `%p` and `%w` prints a Wi-Fi password or a key (ADR 5 item 4). | 5b46f51 |
| P6 | `FuzzExtractPNGHead` | A PNG head that reaches into the pixel data gives what the whole file gives. | a0ce0ce |
| P7 | `FuzzSec2Exchange` | The requested split gives the reply body back; any other mix gives an error or a body of the fixed size, never a panic. | (no fix yet) |
| P8 | `FuzzSessionLink` | In a session no frame leaves in plaintext, no nonce seals both a command and a reply, and frames the firmware never sent change neither the writes nor the results. | ea9faff, f21b35f, 5aa06e6 |
| P9 | `FuzzSessionDropsForgedACK` | `read` never returns a plaintext pipe ACK in a session. | dac36a7 |
| P10 | `FuzzCCMMatchesRFC3610` | CCM equals an RFC 3610 model for any nonce, tag, AAD and plaintext length. | 30d65dc |
| P11 | `FuzzImageFileLimit`, `FuzzShellLineLimit`, `FuzzServeHalfRequest` | Input above its limit fails clearly, in bounded time and memory, and the CLI stays usable. | 7105a46, 2e0edfc, a6aaa01 |
| P12 | `FuzzUpdateShowsTarget` | After uploads, partial refusals, drops and reboots, `Update` shows the target or fails with `ErrDisconnected`. | 50f5499 |
| P13 | `FuzzStateFileTrue` | The `-state` file names nothing or the frame the panel shows. | 46d529f, 50b20ba |
| P14 | `FuzzKeyHeldAndOpens` | The key file or its staged copy holds the display key while it is claimed, and open succeeds whenever a valid key exists. | 86d29ab, efaeece, ed1d01e |
| P15 | `FuzzPreviewKittyFrees` | Preview deletes each kitty image it sends, by id, on the alt screen. | a9741b8, 8befad8 |
| P16 | `FuzzFramesFitTheLink` | No write is larger than `Transport.MaxFrame` (20 to 244); a plaintext update passes on each link, and an upload that cannot end sends no START. | b5be052 |
| P17 | `FuzzPressTrackerReboot` | With restarts and late copies of reboot adverts, each press counts once. | issue #2 |

Fixes with no property: the BLE and BlueZ fixes (the hardware suite covers them); one-case terminal fixes (3718f52, 3560f59, 2dbf6b2, d09a7e7, 31215ad) and cb11bb3 (Windows), which keep the regression test of their fix; 46f3c97, a race of microseconds that a property cannot catch in a stable way; b742fd0, which shows only on arm64, where the CI goldens check it.

### Terminal tests

6. **Real program.** The tuitest tests run the test binary as the program: `TestMain` sees `OD_TUI_FAKE` and runs the CLI on a fake display. The images are stripes, one per ink, so the dither has no error to spread and the goldens stay small.
7. **steep.** `keepGlyphs` keeps block and shade glyphs in snapshots; steep writes "?" for them by default. Timings stay out of snapshots.
8. **Silence is not a hang.** At 1 x 1 the screen shows one cell, so a key changes nothing on it; tuitest fuzz took that silence for a hang. Replay the tape by hand first.

### Hardware tests

9. `hwDial` tries 3 times, because BlueZ scans and service discovery fail at times. Text typed in the same millisecond as Ctrl-C can reach the shell before the signal, so the terminal test waits for the new prompt. The shell reads ahead, so a raw reboot waits for the upload before it is sent, and the test waits 3 s for the drop. `exec.Cmd.Wait` does not wait for a copy goroutine, so the test uses `StdinPipe`. On Windows there is no `/dev/fd` and no `ExtraFiles`, so the test uses a file in the test folder.

### Platforms

10. The completion tests need bash 4 or later (macOS has bash 3.2 in `/bin`). The zsh test replaces `compadd` and `_files` with stubs: a `zpty` test would need a pseudo-terminal, an interactive zsh and a capture harness. The socket path of the serve tests stays short for the macOS limit.

### Cognitive complexity

11. `scripts/cognit-ratchet.sh` runs gocognit v1.3.0 in CI and holds each function above 15 at its score in `scripts/cognit-baseline.txt`. A function gets simpler only where a step removes nesting or a repeated rule, never into shallow helpers. `ExportJSON` stays at 34: it is a flat field table with no nesting deeper than two. `resize` stays at 26: it follows Pillow `ImagingResampleInner` step for step, so its parity is easy to check against that source.
12. A split of a hot loop keeps every float expression as it was, so the goldens stay byte-exact, and an A B B A benchmark checks the speed. Before a split, tests cover the paths that move: `TestPipeProbesAfterSilence` and the other pipe tests for `sendPipe`, `TestUploadOnFake` for the upload command.
13. **Clock edges.** A test that depends on a clock edge runs in a `testing/synctest` bubble. The fake clock does not move between two `time.Now` calls, so the edge is the same on every system. The Windows clock is coarse, so a real-clock test can pass on Linux and fail only on Windows (fix 5f00c93, `TestSec2ClaimAcceptGivesUp`).
14. **Other CPUs (2026-12-14).** CI tests linux/amd64, linux/arm64, Windows and macOS on runners, and 386 natively; the `emulated` job runs `go test -short` for linux/arm/7 and linux/riscv64 under QEMU, because no runner has those CPUs. It runs on `main` only and blocks the release (item 19). A scan of the compiler output (`go build -gcflags=-S ./dither ./imaging`) found no fused float op outside `math.FMA` on riscv64, ppc64le, s390x and loong64, so `TestNoImplicitFMA` on arm64 stands for them: Go fuses by one generic rule. 32-bit ARM turns `a + x*y` into `MULAD` (VMLA), which rounds the product before the add, so it is not fused; the QEMU run checks the goldens there. Local QEMU runs were not possible: the auto-mode check blocks running a downloaded emulator. Since 2027-01-02 it runs in 3 parts for each CPU, as `race` does. In the 4 runs on `main` from 1 January that passed, this job was the last one before the release. Its two slowest packages, the CLI (221 to 507 s) and `dither` (96 to 450 s), shared one runner. Now they do not.
15. **Claims and checks (2026-12-22).** Each claim in the code has a machine check, or it goes. 1,332 comment groups were sorted against the code: 491 only repeated it (394 deleted: function docs and Step labels), 67 were false (rewritten, with 6 more that the readers found), 5 admitted a limit (moved to issues #6 to #10), and 59 rules got a test. `TestADRNamesExist` fails when an ADR names code that is gone. Each bug class of the fix history has a property: `FuzzLocalFilesArePrivate`, `FuzzPreviewUploadSameFrame`, `FuzzUpdateShowsTarget`, `FuzzBlueZFaults` and `FuzzFakesMatchFirmware` (the fakes against a firmware table from these ADRs). Each one fails on the parent of a fix of its class.
16. **API check (2026-12-24).** No check compared the exported API with the last release, so an incompatible change could ship as a patch: `scripts/release-version.sh` releases a patch unless a `Release-As` trailer asks for more, and it ignores "!" in a subject. `scripts/apidiff.sh` runs apidiff (golang.org/x/exp/cmd/apidiff, pinned in the `static` job of `.github/workflows/test.yml`) between the last version tag and HEAD for each library package: all packages but internal, cmd and tools. A package that HEAD does not have counts as removed. An incompatible change fails the job unless the commits since the tag make a breaking release. That needs a commit marked as breaking ("type!:" in the subject, or a "BREAKING CHANGE:" or "BREAKING-CHANGE:" footer line) and a `Release-As` trailer at the next minor version under v0 (`.svu.yml` has `v0: true`), or at the next major version from v1. The script reads the trailer as `release-version.sh` does. Git does not parse "BREAKING CHANGE:" (with a space) as a trailer, so a `Release-As` line in the same paragraph is not a trailer either, and the release is a patch; the check then fails too. `scripts/apidiff_test.sh` tests these rules with a fake apidiff in temporary repositories. The job runs on pull requests and on pushes to main, and the release waits for the test workflow, so a failure also stops the release. The real apidiff runs only in CI.
17. **Limit of `Release-As` (2026-12-28).** The release script reads the trailer from each commit since the last tag, so a commit of another person in a merged pull request could choose the version, for example 1.999999.0. The Go proxy keeps a version for good. The script now takes only the next minor or the next major version, and the `static` job runs it on each pull request, so a wrong trailer shows before the merge. Cases: `scripts/release-version_test.sh`.
17b. **Check of the files (2027-01-02).** A public version stays for good, and the tests of `version` set its text themselves. So `scripts/release-check.sh` checks the draft before the attestation: the checksums, the content of the 6 archives, the system, CPU and commit of each program, the version that the program for the runner prints, and the files on GitHub. A start by hand also needs a run of `test.yml` on `main` that passed for that commit. Not checked: the other 5 programs do not run, and a wrong name in `-X` passes, because the program then prints the tag that Go stamps into it. Cases: `scripts/release-check_test.sh`.
18. **No silent skip (2026-12-31).** `go test` without `-v` does not show a skipped test, and the Go cache can give an old result. In the CI run of v0.17.0, 11 package results came from the cache, and no runner had fish (the ARM one also had no bubblewrap), so the tests that need them skipped there with no sign. Now `scripts/test-strict.sh` fails on each skip that `scripts/test-skips.txt` does not allow for that system, CPU or short run, and when no test runs. `scripts/ci-tools.sh` installs the tools that tests need. The oracle, TLA+ and Lean checks run in CI too, with TLC and Lean pinned by hash. TLC is v1.7.4: the file of v1.8.0 is replaced at each upstream build, and a wrong hash would stop each release. A short run also left out the 12 `dbs` goldens with a `continue`; they take 0.2 s and now run on each CPU. Still by hand: the hardware tests (CI only vets their code) and long fuzz runs. The first full run found a race in `TestShellReadsTheConfigAgainAfterAReconnect`: since `volume -set` does not restart the display, the shell can read a line before it sees the drop (1 of 48 runs under load). The test now asks until the shell has the new volume. `go test` also prints ok when a `TestMain` ends with `os.Exit(0)`, after a failed test or with no test run. One such package hid a failed test from the script in a trial (2027-01-02), because other packages had results. The script now fails when a package that is ok has a failed test or no result at all. No package did this at that time. A job with `-short` gets no zsh and no fish (2027-01-02). Its runner image has the other tools, so it downloads nothing: a slow mirror once held such a job for 234 s. The full run on Linux and macOS keeps all shell tests.
19. **What CI is for (2026-12-31).** Each push to `main` that passes becomes a release, so CI has two jobs: it gives a pull request a fast answer, and it stops a bad release. A pull request can take a result from the Go test cache. `main` runs all tests with no cached result, and it alone writes the Go caches. `weekly.yml` starts the same run each week, because tools and runner images change.

| Job | The fault that only it finds | Pull request | `main` |
|---|---|---|---|
| `static` | format, complexity, a changed API, a wrong release version, a build that fails on arm/7, riscv64 or Windows on ARM | yes | yes |
| `test` | wrong output or behaviour on Linux (amd64, arm64), Windows and macOS | with cache | all |
| `race` | data races and most timing faults, in 3 parts. `-short` and `TestMatcherAllColors` stay out: they run in `test` | with cache | all |
| `int32` | sizes that do not fit in a 32-bit `int`, with linux/386 | with cache | all |
| `new-tests` | a test that passes without its change, or that is not stable | yes | no |
| `oracle` | output that differs from py-opendisplay on random input | yes | yes |
| `proofs` | a rule that breaks in a TLA+ model or a Lean proof, or a run of the CLI that the model refuses | models and proofs when their files changed | all |
| `emulated` | wrong bytes on 32-bit ARM and RISC-V, and races that need a slow CPU | no | yes |
| `gate` | a job that did not run: GitHub counts a skipped job as a pass | yes | yes |

19b. **Selection by content.** Go takes a cached pass only when the test binary, the flags, the environment and the files that the test opened are the same. It compares a file by size and time, and a checkout gives each file a new time. `scripts/stable-times.sh` sets the time from the git hash of the content, so a change of a README runs almost no test. A new line in a Go file, also a comment, runs each package that links the file, because the line numbers change. Go does not see a file that only a child process opens: such a test opens the file itself too. Go also does not see a changed tool (`dbus-daemon`, `sh`, `bash`, `fish`, `zsh`, `bwrap`; a quarter of the tests of the CLI and of `transport/ble` need one). The name of the cache holds a hash of `scripts/ci-tools.sh`, `test.yml` and the actions, so a pull request that changes the tools itself runs everything. A new runner image can still give a wrong pass on a pull request. The full run on `main` finds it before the release.

19c. **Trial of the cache.** Until 20 pushes pass with no wrong result, `TEST_SHADOW` runs each package that came from the cache a second time without it. A package that then fails stops the pull request. This finds only a wrong result that matters on that day, so the audit of the files (item 19b) is the stronger proof. Before the trial, 25 planted changes ran with and without the cache on the 18 packages that have tests, without the CLI, `transport/ble` and the benchmark. Tests without the cache found 18, and the cache hid none of these. 2 showed gaps in the tests, which now have a case. 5 had no effect on a result. On average 2.3 of the 18 packages ran again. An audit with 45 more changes, this time also for the CLI and `transport/ble`, found no wrong pass after the fixes of the 3 tests that hid a read.

19d. **New tests.** `scripts/new-tests.sh` runs each new test on the old code, where it must fail, and 20 times under load, where it must pass. A test for behaviour that was right before needs the trailer `Test-Proof: NAME: what was broken to see it fail`; a removed test needs `Test-Removed: NAME: why nothing is lost`. Limits: it does not see a new case in an old test or a test behind a build tag, a test file that does not build on the old code counts as a fail, and 20 runs find a fault of 1 in 48 runs only 1 time in 3.

19e. **Failure on `main`.** `scripts/ci-alert.sh` opens one issue with the failed tests, the last commit that passed and the first commit after it. The next push that passes closes it; a weekly pass does not, because it makes no release. `scripts/ci-rerun.sh` runs a run again when a job got no runner, at most twice, and only when no other job failed: a repeat of a failed test could turn a flaky pass into a release. When the third attempt gets no runner either, the issue says so. Each job has a time limit (2027-01-02); before, a hung job could hold the next push for 6 hours, the limit of GitHub. Go ends a hung package and prints its stack after its own limit (10 minutes, and 40 under QEMU), so the limit of a test job is longer. GitHub cancels a job at its limit, and the alert now reads a cancelled run on each attempt, so a release that hangs opens an issue too. A run that a person cancels on `main` also opens one: it made no release.

19f. **Rejected.**

| Idea | Why not |
|---|---|
| Reuse the result of a pull request when `main` has the same tree | It saves about 6 min of runner time for each merge and no waiting time, because the release waits for `emulated`. The API check reads tags and commit messages, which are not in the tree, so it could pass wrongly. |
| Nix | It gives the same tools on Linux and macOS, not on Windows. The Go cache already selects by content. |
| Select tests by a list of paths | A list gets old without a sign, and nothing shows a test that should have run. |
| Merge queue | GitHub gives it only to repositories of an organization. |
| ARM runners for arm/7 | Only some of the hosts can run 32-bit code (actions/runner-images#15508). |
| Delete or repeat flaky tests | Each of the first 3 unstable tests led to a fix in the product (e3b1f5e, 60bbab5, d9dbd27). |

20. **Time in tests (2027-01-01).** A test failed on a busy machine when it compared wall time with a small limit. The rules:

    - A test waits for an event, not for a time. A limit that only a hung program reaches is long, and it is multiplied by `slow`.
    - A test of a product time limit runs in a `testing/synctest` bubble (item 13), so it checks the real limit with no wait.
    - `FuzzBlueZFaults` counts its limits on a clock that moves only while the machine serves the process (`workClock`). Beside two busy loops on a loaded machine it failed in 6 of 8 runs before, and in 0 of 16 after. A later trial with less load did not repeat the failure (0 of 14 before).
    - `TestEachEndClosesTheLink` gave a whole upload 5 s after its pipe closed, but a closed pipe does not stop an upload. The 5 s now start at the last write. With 7 % of one CPU, 2 and 4 of its 90 cases failed in two runs before, and none after.
    - The terminal tests run in parallel, because they mostly wait for another process.

    Two of the unstable tests showed faults of the program: the preview posted 418 progress messages for one send, and a D-Bus connection that closed in a connect stopped the program (ADR 8 item 38).

## Consequences

- A change to a reference library means new goldens, not new tolerances.
