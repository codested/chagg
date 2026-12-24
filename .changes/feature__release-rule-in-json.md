---
bump: minor
---

# The JSON says how release tags are named

`chagg generate --format json` now has `release_rule`: the tag prefix, whether tags start with `v`, whether your config lets chagg create release tags, and whether `v1` and `v1.4` move along. A tool that creates the tag, such as chagg.dev, can name it exactly like `chagg release`.
