# go-opendisplay agent notes

- Version before a push: run `git fetch --tags && scripts/release-version.sh` before you state a version or ask for a push. A `feat` commit alone gives a patch release here. A minor release needs a `Release-As: X.Y.Z` trailer on a commit in the push.
- Signatures: `git log --format=%G?` shows N, because no `gpg.ssh.allowedSignersFile` is set. Check a commit with `git cat-file commit HEAD | grep -c "BEGIN SSH SIGNATURE"` (1 = signed).
- Go proxy after a release: when `go list -m github.com/cr2007/go-opendisplay@vX.Y.Z` says not found, run the same command with the full commit hash. The proxy then fetches and serves the tag.
- Keys and security: with a key, `Open` refuses an unclaimed display (`ErrUnclaimed`, ADR 3 item 17); only `claim` and `unclaim` go on. A name target that finds a display with no key file is refused while other key files exist (`CheckNamed`, item 18). Keep both rules when a new open path is added.
- Hardware suite (`go test -tags hardware`): the person runs it, because it needs the device address from the key folder, which an agent must not open. Ask the stillboard agent for an OK first.
- Encoders write rows through `packRows` (imaging/encode.go); a new encoder uses it, not its own row buffer.
