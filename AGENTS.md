# go-opendisplay agent notes

- Version before a push: run `git fetch --tags && scripts/release-version.sh` before you state a version or ask for a push. A `feat` commit alone gives a patch release here. A minor release needs a `Release-As: X.Y.Z` trailer on a commit in the push.
- Signatures: `git log --format=%G?` shows N, because no `gpg.ssh.allowedSignersFile` is set. Check a commit with `git cat-file commit HEAD | grep -c "BEGIN SSH SIGNATURE"` (1 = signed).
- Go proxy after a release: when `go list -m github.com/cr2007/go-opendisplay@vX.Y.Z` says not found, run the same command with the full commit hash. The proxy then fetches and serves the tag.
