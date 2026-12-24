---
bump: minor
---

# From a prerelease to the stable release

After `chagg release --pre beta`, `chagg release` creates the stable version, also when nothing changed since the last beta. The changelog of the stable version has the changes of all its prereleases. A small fix during a beta no longer lowers the version: after `1.1.0-beta.1` comes `1.1.0-beta.2`, then `1.1.0`.

`chagg release 1.0.0-beta.1` creates exactly that version. Before, it created `1.0.0`.
