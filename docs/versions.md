# Versions

Each push to `main` that passes CI is a release, so the patch version goes up with each push:
`v0.0.1`, `v0.0.2`, `v0.0.3`. A commit with the trailer `Release-As: 0.1.0` sets a higher version:
only the next minor or the next major version. The `apidiff` job prints the version that a pull request releases.
The 0.y.z versions have no compatibility promise (the library is experimental).

- `@latest` gives the newest release. `@main` gives the newest commit, also before its release.
- `opendisplay version` prints the version of a binary.
- A version tag never moves. A bad version gets a `retract` line in `go.mod` and a new version.
