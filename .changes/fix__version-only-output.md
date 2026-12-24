---
bump: patch
---

# Only the version from chagg release --version-only

In a repository without a release, `chagg release --version-only` printed a note before the version, which broke scripts that read it. The note now goes to standard error.
