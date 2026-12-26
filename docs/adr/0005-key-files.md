# 5. Key files

- Status: accepted
- Date: 2026-12-04

## Context

A key file holds the device key. Its default path holds the MAC address of the display, which is personal data.

## Decision

1. **Mode 0600.** `SaveKey` writes a temp file from `os.CreateTemp`, which has mode 0600, and renames it over the key file. A config file that holds a key is written by `writePrivate`. It sets the mode first, because `os.WriteFile` keeps the mode of a file that exists.
2. **No path in messages.** `bareErr` removes the file names from key errors. The warning for a key file that other users can read (as ssh gives) does not name the file.
3. **Windows.** Go reports only the read-only bit of a file mode there, so a writable file always reads as 0666. The open-key warning and the tests of mode 0600 skip Windows (`TestSaveKey`).
4. **No secrets in output.** The `info` struct holds only the fields that `info` prints, never the key or the Wi-Fi password. Property P5 (`config/redact_property_test.go`) checks that no `fmt` verb prints them.
5. SEC2 keys are saved before the display commits them. See ADR 3.
6. **One key file for each display (2026-12-20).** The user can name one key file for all displays (`-key-file` or `$OPENDISPLAY_KEY_FILE`). `claim` then replaced the key of another display, with no copy, also when the claim failed later (`spec/tla/KeysShared.cfg`). `claim` now refuses a named file that exists, before it connects (`TestClaimKeepsAnExistingKeyFile`), and `unclaim` keeps a named file (`TestUnclaimKeepsAFileOfTheUser`). A claim with a named file that does not exist failed before; now it works (`TestClaimOpensWithANewKeyFile`). The tool cannot see that two displays share a file with the same key, so a rotation can still replace it: the help says to use one file for each display.
7. **Windows and power loss.** `SaveKey` syncs the folder after the rename, but Windows has no such sync. A power loss just after a claim can lose the new key there (`KeysNoDirSync.cfg`). Accepted: the time is very short, and a factory reset repairs it.
8. **A held key file on Windows (2026-12-27).** While another program has the file open, or while a replace runs, a rename or an open can fail with access denied or a sharing violation. `untilFree` then tries again, with waits of 1 ms, 2 ms, 4 ms and so on, for about 2 s. Go does the same in `cmd/internal/robustio`. Before, only the rename waited, and `LoadKey` failed at once.
   - "Not found" does not wait: the file can really be missing, and most calls have no key file.
   - The waits have no random part. Jitter spreads many clients that try at the same moment. Here, two programs at most use the file.
   - A file that the user may not read now gives its error after 2 s on Windows.
   - `TestPromoteKeyNeverLeavesNoKeyFile` failed once in CI: 132 errors of `os.Stat` in one run. It counted each error as a missing file. It now counts only "not found" and prints the first other error.

## Consequences

- An error text or a log line can be shared without the MAC address.
