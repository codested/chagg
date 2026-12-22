---
bump: patch
---

# Help and README only name flags that exist

`chagg generate --help` and its error message named `--no-show-staging`, which chagg does not accept; the flag is `--show-staging=false`. The README example for the next version now works: `chagg release --version-only`, without `--dry-run`. It also names the Go version needed to build from source, the commands that take `--format json` and all five GitHub actions.
