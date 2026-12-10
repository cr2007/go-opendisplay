# go-opendisplay agent notes

- Version before a push: run `git fetch --tags && scripts/release-version.sh` before you state a version or ask for a push. A `feat` commit alone gives a patch release here. A minor release needs a `Release-As: X.Y.Z` trailer on a commit in the push.
- Signatures: `git log --format=%G?` shows N, because no `gpg.ssh.allowedSignersFile` is set. Check a commit with `git cat-file commit HEAD | grep -c "BEGIN SSH SIGNATURE"` (1 = signed).
- Go proxy after a release: when `go list -m github.com/cr2007/go-opendisplay@vX.Y.Z` says not found, run the same command with the full commit hash. The proxy then fetches and serves the tag.
- Keys and security: with a key, `Open` refuses an unclaimed display (`ErrUnclaimed`, ADR 3 item 17); only `claim` and `unclaim` go on. A name target that finds a display with no key file is refused while other key files exist (`CheckNamed`, item 18). Keep both rules when a new open path is added.
- Hardware suite: `env -u OPENDISPLAY_DEVICE flock /run/user/$UID/opendisplay-device.lock go test -tags hardware -count=1 -v .`, output masked. With no `OPENDISPLAY_DEVICE` it finds the only display in range. Never list the key folder for the address. Ask the stillboard agent in its chat for an OK first, and tell it when the test ends.
- Test images fill the panel (800x480, 5:3): use `-fit cover` or a 5:3 image. The 4:3 test photo with the default fit fills only 640 of the 800 columns.
- Home folder in tests: `os.UserHomeDir` reads `USERPROFILE` on Windows, not `HOME`. A test that changes the home folder calls `tempHome` (key_test.go), which sets both.
- Encoders write rows through `packRows` (imaging/encode.go); a new encoder uses it, not its own row buffer.
