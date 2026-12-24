---
bump: patch
---

# The first stable release keeps the `v` of your prereleases

With only prereleases such as `v1.0.0-rc.1` in the repository, `chagg release` could suggest `v0.1.0` and then create `0.1.0`. It now keeps the `v`, unless `release.v-prefix` says otherwise.
