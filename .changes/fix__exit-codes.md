---
bump: patch
---

# Exit codes are as documented

Unknown commands, unknown flags and unsupported values of `--format` exit with `2`, a failed push with `1`, and an existing tag with `3`. Errors from Git now include its reason. After a failed push, chagg says that the tag exists locally and how to push or remove it.
