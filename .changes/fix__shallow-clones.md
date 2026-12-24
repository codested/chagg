---
bump: patch
---

# A clear error in shallow clones

In a clone without the full history, chagg assigned changes to the wrong versions. `chagg log`, `generate` and `release` now stop there and say how to fix it: `git fetch --unshallow --tags`, or `fetch-depth: 0` for `actions/checkout`.

`chagg check` still validates entries in a shallow clone, and shows their version as `unknown`.
