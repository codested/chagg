---
bump: minor
---

# Next version in the JSON output

`chagg generate --format json` adds `next_version` and `next_tag` to the staging group: the version `chagg release` would create, computed with the same rules (entry bump, type default, tag prefix, `release.v-prefix`). chagg.dev uses it to suggest the next release and to tag it from the web.

`chagg release 1.4.0` now follows the tag history when the version is given without `v` and `release.v-prefix` is `auto`: in a repository tagged `v1.3.0` it creates `v1.4.0` instead of a plain `1.4.0` tag. Set `release.v-prefix: never` to keep plain tags.
