![chagg](README.logo.png)

`chagg` is a release-note workflow for Git repositories.

Instead of writing changelogs at release time, you collect small change entry files in `.changes/`. `chagg` then
validates them, shows release previews, generates Markdown changelogs, and creates the next release tag.

**Full documentation at [chagg.dev/docs](https://chagg.dev/docs)**

## Installation

**Quick install** (Linux, macOS, and Windows in Git Bash):

```bash
curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh
```

The script compares the download with the release's checksums and installs nothing if they don't match or are missing.

<details>
<summary><strong>Other methods</strong></summary>

**Pin a specific version:**

```bash
curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh -s -- --version 0.16.0
```

**Custom install directory** (default: `/usr/local/bin`, on Windows `~/bin`):

```bash
curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh -s -- --dir ~/.local/bin
```

**From source** (requires Go 1.26+):

```bash
go install github.com/codested/chagg/cmd/chagg@latest
```

**Manual download:**

Download the file for your platform from the [releases page](https://github.com/codested/chagg/releases). On Linux and macOS, make it executable and move it to a directory in your `PATH` as `chagg`. On Windows, unpack the zip and move `chagg.exe` to a directory in your `Path`. `checksums.txt` on the same page has the SHA-256 of each file.

</details>

## Quick start

```bash
chagg init                   # one-time setup — creates .changes/
chagg add auth/new-login     # create a change entry
chagg check                  # validate all entries
chagg log                    # preview staging changes
chagg generate > CHANGELOG.md  # generate markdown changelog
chagg release                # create the next version tag
```

## Typical release flow

```bash
# 1) Add entries while developing
chagg add feat__oauth-login --body "Add OAuth login." --no-prompt
chagg add auth/fix__session-timeout --type fix --bump minor

# 2) Validate and preview
chagg check
chagg log

# 3) Generate and release
chagg generate > CHANGELOG.md
chagg release --push
```

## Scripting and piping

`chagg check`, `log`, `generate` and `config` take `--format json` for machine-readable output. JSON includes `schema_version` for forward-compatible parsing.

```bash
chagg generate --format json | jq '.groups[].types[].entries[].preview'
chagg log --format json | jq '.next_tag'
chagg generate --format json | jq '.groups[] | select(.isStaging) | .next_version'
chagg check --format json | jq '.summary'
chagg config --format json | jq '.git_write'
VERSION=$(chagg release --version-only)
echo "Long description" | chagg add feat__foo --body - --bump minor
```

In `chagg generate --format json`, the staging group carries `next_version` (bare SemVer, e.g. `1.4.0`) and `next_tag` (the tag `chagg release` would create, with module tag prefix and `v` if the repository uses it). Both follow the same rules as `chagg release`: the highest bump of the staging entries (an entry's `bump` first, then its type's default) applied to the latest stable tag, `0.1.0` without tags, and `release.v-prefix`.

To release a version you chose yourself, pass it to `chagg release`: `chagg release 1.4.0 --push`. With `release.v-prefix: auto`, a version given without `v` follows the latest stable tag, so in a repository tagged `v1.3.0` this creates `v1.4.0`.

Use `-q` / `--quiet` to suppress informational messages in scripts.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | General error (I/O failure, git error) |
| `2` | Validation error (malformed entry, invalid flag value) |
| `3` | Conflict (tag already exists, uncommitted changes) |

## Documentation

| Topic | Link |
|-------|------|
| Getting Started | [chagg.dev/docs/getting-started](https://chagg.dev/docs/getting-started) |
| Installation | [chagg.dev/docs/installation](https://chagg.dev/docs/installation) |
| Configuration | [chagg.dev/docs/configuration](https://chagg.dev/docs/configuration) |
| Change Entries | [chagg.dev/docs/change-entries](https://chagg.dev/docs/change-entries) |
| CI Integration | [chagg.dev/docs/ci-integration](https://chagg.dev/docs/ci-integration) |
| Several Apps in One Repository | [chagg.dev/docs/multi-module](https://chagg.dev/docs/multi-module) |
| Command Reference | [chagg.dev/docs/commands](https://chagg.dev/docs/commands) |
| Web Dashboard | [chagg.dev/docs/web-dashboard](https://chagg.dev/docs/web-dashboard) |

## GitHub Action

The [`chagg-github-actions`](https://github.com/codested/chagg-github-actions) provides a composite action for each step:

- **CI** — validates entries on every push/PR, posts changelog preview comments
- **Release** — generates changelogs on version tag push, exposes `changelog`, `version`, `module` and `module_dir` outputs
- **Tag** — tags the commit someone released with the **Release** button in chagg
- **Deploy** — tells chagg that a version is deployed
- **Sync** — uploads the full changelog history to chagg

## Community

- [Contributing](CONTRIBUTING.md)
- [Code of Conduct](CODE_OF_CONDUCT.md)
- [Report an issue](https://github.com/codested/chagg/issues)
