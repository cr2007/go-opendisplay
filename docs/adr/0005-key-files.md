# 5. Key files

- Status: accepted
- Date: 2026-12-04

## Context

A key file holds the device key. Its default path holds the MAC address of the display, which is personal data.

## Decision

1. **Mode 0600.** `SaveKey` writes the key file with `safefile.Write` (item 9), and a config file that holds a key goes the same way. The mode is 0600 from the start, because `os.WriteFile` keeps the mode of a file that exists.
2. **No path in messages.** `safefile.Bare` removes the file names from key errors. The warning for a key file that other users can read (as ssh gives) does not name the file.
3. **Windows.** Go reports only the read-only bit of a file mode there, so a writable file always reads as 0666. The open-key warning and the tests of mode 0600 skip Windows (`TestSaveKey`).
4. **No secrets in output.** The `info` struct holds only the fields that `info` prints, never the key or the Wi-Fi password. Property P5 (`config/redact_property_test.go`) checks that no `fmt` verb prints them, except `%p` and `%w` (2027-01-01).
   - These two verbs show the key or the password of `EncryptionKey`, `WifiPassword`, `SecurityConfig` and `WifiConfig`. For a wrong `%p` or `%w`, `fmt` does not call `Format`. It prints the raw value by reflection.
   - No method can change that. Another type for the two fields could, but it breaks the exported API, so the limit stays (`TestTwoVerbsShowSecrets`).
   - `go vet` reports `%w` for these types. It does not report `%p`, because the types have a `Format` method.
5. SEC2 keys are saved before the display commits them. See ADR 3.
6. **One key file for each display (2026-12-20).** The user can name one key file for all displays (`-key-file` or `$OPENDISPLAY_KEY_FILE`). `claim` then replaced the key of another display, with no copy, also when the claim failed later (`spec/tla/KeysShared.cfg`). `claim` now refuses a named file that exists, before it connects (`TestClaimKeepsAnExistingKeyFile`). It checks again just before it saves the key, because the user types the code in between, and another command can make the file in that time; the claim then ends before CONFIRM (`TestClaimKeepsAKeyFileThatComesLater`, 2026-12-28). A claim that fails after the save keeps the file, because the display can be claimed (ADR 3 item 19). The next claim refuses this file, so the error names it and says to name a new one (`TestRefusedClaimSaysHowToClaimAgain`). Also `unclaim` keeps a named file (`TestUnclaimKeepsAFileOfTheUser`). A claim with a named file that does not exist failed before; now it works (`TestClaimOpensWithANewKeyFile`). The tool cannot see that two displays share a file with the same key, so a rotation can still replace it: the help says to use one file for each display.
7. **Windows and power loss.** `safefile.Write` syncs the folder after the rename, but Windows has no such sync. A power loss just after a claim can lose the new key there (`KeysNoDirSync.cfg`). Accepted: the time is very short, and a factory reset repairs it.
8. **A held key file on Windows (2026-12-27).** While another program has the file open, or while a replace runs, a rename or an open can fail with access denied or a sharing violation. `untilFree` then tries again, with waits of 1 ms, 2 ms, 4 ms and so on, for about 2 s. Go does the same in `cmd/internal/robustio`. Before, only the rename waited, and `LoadKey` failed at once.
   - "Not found" does not wait: the file can really be missing, and most calls have no key file.
   - The waits have no random part. Jitter spreads many clients that try at the same moment. Here, two programs at most use the file.
   - A file that the user may not read now gives its error after 2 s on Windows.
   - `TestPromoteKeyNeverLeavesNoKeyFile` failed once in CI: 132 errors of `os.Stat` in one run. It counted each error as a missing file. It now counts only "not found" and prints the first other error.
   - Since 2026-12-28 the wait is in `internal/safefile`, so the state file and the config files have it too. Before, only the key file waited.
9. **One writer for each file that matters (2026-12-28).** `SaveKey`, `export-config`, `backup-config` and `-state` each had their own copy of "write, sync, rename", and only `SaveKey` synced the folder. Now `internal/safefile` does it for all of them: a temporary file next to the target, a sync of the data, the rename, a sync of the folder.
   - Method: ALICE (OSDI 2014). `strace` recorded the calls of the real CLI on the fake BlueZ. A program then built each disk state that a stop or a power loss can leave, and ran the real readers on it. `TestNoStopLosesOrCutsAFile` keeps the check for the writer: its disk holds only what a sync made safe.
   - A power loss a few seconds after an upload brought the old `-state` file back: see ADR 7 item 8.
   - A folder that the system cannot sync is no error: a folder that the user cannot read (EACCES), or a file system that answers EINVAL or ENOTSUP. PostgreSQL does the same (`fsync_fname_ext`). The file is there, and only the short risk of item 7 stays. Before, `claim` said "the new key was not saved" and aborted, with the new key in the key file (`TestSaveKeyInAFolderThatDoesNotOpen`). Another error, such as EIO, still stops the claim, and the text says that the file is there (`TestFolderSync`).
   - An error names the file of the user, not the temporary file.
   - `SaveKey` makes the key folder with `safefile.MkdirAll`, which syncs each new folder entry too. POSIX lets a power loss drop a new folder with the key file in it. A file system that writes earlier folder changes at each sync, as ext4 is expected to do, keeps it. The key file is the only copy of the key, so the code does not rely on that (`TestMkdirAllSurvivesAPowerLoss`).
   - A kill leaves the temporary file `.opendisplay-*` (mode 0600, it can hold a key). No cleanup removes it: the file can belong to another program that still writes. The user can delete it.
   - The PNG files of `-preview` and `render-demo` used `os.WriteFile`, so a full disk destroyed the old picture. Since 2026-12-28 `writeOutput` replaces a regular file with `safefile.Replace`, which keeps its mode, and a symbolic link still points to it (`TestAFailedPictureWriteKeepsTheOldFile`). A new file, a device such as `/dev/stdout` and a file in a folder that takes no new file are still written in place (`TestWriteOutputWithoutARename`). So is a picture that is a mounted file, as in a container, because a rename cannot replace it (`TestPictureThatIsAMount`). Cost: when the picture has a second hard link, that name keeps the old picture.

## Consequences

- An error text or a log line can be shared without the MAC address.
