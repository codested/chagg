---
bump: patch
---

# No endless prompt without input

`chagg add` without a terminal, for example with `</dev/null` in a script, repeated its question forever. It now works as with `--no-prompt`: it uses the defaults, or stops and names what is missing. The same goes for all other prompts when the input ends.
