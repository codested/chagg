---
bump: patch
---

# Outside a Git repository, chagg says so

`chagg log`, `check`, `config` and other commands searched the whole disk when they ran outside a Git repository. They now stop at once with a clear message.
