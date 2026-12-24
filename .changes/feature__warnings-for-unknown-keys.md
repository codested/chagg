---
bump: minor
---

# chagg check finds misspelled keys

A misspelled key such as `bmup: major` in a change entry, or an unknown one in `.chagg.yaml`, was ignored without a word. `chagg check` now shows a warning with the line and the key you may have meant.

Warnings do not make the check fail, so your CI stays green. With `--format json` they are in `warnings` of each entry and in `config_warnings`.
