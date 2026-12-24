---
bump: patch
---

# go install builds know their version

`chagg --version` said `dev` after `go install github.com/codested/chagg/cmd/chagg@latest`. It now shows the version that Go installed.
