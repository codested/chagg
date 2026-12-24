---
bump: patch
---

# next_tag is null without staging changes

In `chagg log --format json`, `next_tag` was the sentence "none (no staging changes)" when there was nothing to release. It is now `null`. With `--audience`, `--component` or `--type`, the next version is still the one of all staging changes.
