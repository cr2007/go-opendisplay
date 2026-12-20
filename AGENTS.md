# go-opendisplay agent notes

- Version before a push: run `git fetch --tags && scripts/release-version.sh` before you state a version or ask for a push. A `feat` commit alone gives a patch release here. A minor release needs a `Release-As: X.Y.Z` trailer on a commit in the push.
- Signatures: `git log --format=%G?` shows N, because no `gpg.ssh.allowedSignersFile` is set. Check a commit with `git cat-file commit HEAD | grep -c "BEGIN SSH SIGNATURE"` (1 = signed).
- Go proxy after a release: when `go list -m github.com/cr2007/go-opendisplay@vX.Y.Z` says not found, run the same command with the full commit hash. The proxy then fetches and serves the tag.
- Keys and security: with a key, `Open` refuses an unclaimed display (`ErrUnclaimed`, ADR 3 item 17); only `claim` and `unclaim` go on. A name target that finds a display with no key file is refused while other key files exist (`CheckNamed`, item 18). Keep both rules when a new open path is added.
- Hardware suite: `env -u OPENDISPLAY_DEVICE flock /run/user/$UID/opendisplay-device.lock go test -tags hardware -count=1 -v .`, output masked. With no `OPENDISPLAY_DEVICE` it finds the only display in range. Never list the key folder for the address. Ask the stillboard agent in its chat for an OK first, and tell it when the test ends.
- Test images fill the panel (800x480, 5:3): use `-fit cover` or a 5:3 image. The 4:3 test photo with the default fit fills only 640 of the 800 columns.
- Home folder in tests: `os.UserHomeDir` reads `USERPROFILE` on Windows, not `HOME`. A test that changes the home folder calls `tempHome` (key_test.go), which sets both.
- Encoders write rows through `packRows` (imaging/encode.go); a new encoder uses it, not its own row buffer.
- Button claim: a hold that does not come (BAD_STATE after the 60 s window, or the 65 s client limit) gives `ErrAcceptTimeout`. A link drop after the prompt must not: the hold may have claimed the display, and the saved key then opens it (`TestSec2ClaimAcceptDropIsNotTimeout`).
- Times across a suspend: compare stored `time.Now` values after `Round(0)` (wall clock). The monotonic clock stops during a suspend on Linux (`BatteryFilter.Add`, ADR 11 item 8b). No test can make the two clocks differ.
- Clock-edge tests run in a `testing/synctest` bubble, so the coarse Windows clock gives the same result as Linux (ADR 15 item 13).
- After a resume, a D-Bus error `Method "Get" with signature "ss" on interface "org.freedesktop.DBus.Properties" doesn't exist` means a BlueZ object was missing for a moment. It is transient; a retry after some seconds works.
- The auto-mode check blocks `go run <tool>@<version>` and tool installs (deadcode, gremlins, dupl). Do not work around it; ask the person.
- Device lock: the CLI takes `devicelock.Path()` in `devFlags.find`, before the scan, and keeps it until the process ends; another holder gives `errDeviceBusy`. The `flock` wrapper of the hardware rules still works: the CLI sees that a parent process has the lock file open (Linux `/proc`) and takes no lock (ADR 12 item 20). A new CLI open path goes through `devFlags.find`.
- Slow CPUs: a test that waits for a time scales the wait by `slow` (`cmd/opendisplay/slow_*_test.go`: 6 under `-race`, and on arm and riscv64). The QEMU CI jobs are about 27 times slower; a fixed 10 s wait failed there.
- Windows temp folders: Windows cannot delete an open file. Register the cleanup that closes a file or lock after `t.TempDir`, so that it runs first.
- Before each commit, run `git diff --cached --stat`. A change staged in an earlier step (such as a deletion) goes into the next commit.
- Release job cancelled after about 15 minutes with no steps: GitHub had no free macOS runner. It is not a code fault. Run `gh run rerun <run-id>`; this is safe while the commit is the tip of `main`, and a released version is skipped.
