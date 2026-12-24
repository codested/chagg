![chagg](README.logo.png)

`chagg` is a release-note workflow for Git repositories.

Instead of writing changelogs at release time, you write a short note with each change, a small file in `.changes/`
that the commands call a change entry. `chagg` then validates them, shows release previews, generates Markdown changelogs, and creates the next release tag.

**Full documentation at [chagg.dev/docs](https://chagg.dev/docs)** · [Try it in the browser](https://chagg.dev/demo)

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
curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh -s -- --version 0.17.0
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
chagg add auth/new-login     # create a change entry and stage it
chagg check                  # validate all entries
chagg log                    # preview staging changes
git commit -m "New login"    # commit the entry with the change
chagg release                # create the next version tag
chagg generate -n 0          # print the changelog of all releases
```

## Typical release flow

```bash
# 1) Add entries while developing, and commit them with the change
chagg add feat__oauth-login --body "Add OAuth login." --no-prompt
chagg add auth/fix__session-timeout --body "Sessions last a day." --bump minor --no-prompt
git commit -m "Add OAuth login"

# 2) Validate and preview
chagg check
chagg log

# 3) Release: tag the pushed commit and push the tag
git push
chagg release --push

# 4) Optional: keep the changelog in the repository
chagg generate -n 0 > CHANGELOG.md
git add CHANGELOG.md
git commit -m "Update the changelog"
git push
```

`chagg release` stops when there are uncommitted changes or commits that are not pushed, so write `CHANGELOG.md` after the release. Then it also has the new version in place of "Unreleased".

An entry belongs to the first release whose history contains the commit that added it. A pull request merged after a release is in the next one, however old its commits are. A fix you cherry-pick to a hotfix release is listed there once the hotfix branch is merged back. A change reverted before a release is in the one that has it again. chagg needs the full history for this: in a shallow clone, `log`, `generate` and `release` stop and tell you to run `git fetch --unshallow --tags`, or to set `fetch-depth: 0` for `actions/checkout`.

### Prereleases

```bash
chagg release --pre beta     # 1.1.0-beta.1, then 1.1.0-beta.2, …
chagg release 2.0.0-rc.1     # or name the version
chagg release                # 1.1.0
```

The notes of a prerelease have the changes since the one before it. The stable release after them has all their changes, also when nothing was added since the last prerelease.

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

In `chagg generate --format json`, the staging group carries `next_version` (bare SemVer, e.g. `1.4.0`) and `next_tag` (the tag `chagg release` would create, with module tag prefix and `v` if the repository uses it). Both follow the same rules as `chagg release`: the highest bump of the staging entries (an entry's `bump` first, then its type's default) applied to the latest stable tag, `0.1.0` without tags, and `release.v-prefix`. After a prerelease, the changes in it count too, and the version is at least the one it announced. In `chagg log --format json`, `next_tag` is `null` when there are no staging changes.

With staging changes in the output (also with `--only-staging`), the JSON has `release_rule`: how `chagg release` names a tag at this commit. chagg.dev uses it to create the same tag when you release there.

| Field | Meaning |
|-------|---------|
| `commit` | The commit the rule is for |
| `tag_prefix`, `v_prefix` | A tag is `tag_prefix`, then `v` if `v_prefix` is `true`, then the version |
| `create_tag` | `false` when your config doesn't let chagg create release tags |
| `alias_tags` | `true` when a release also moves its major and minor tags, such as `v1` and `v1.4` |
| `latest_stable_tag` | The latest stable release tag, or `null` |
| `config` | `path` and Git `blob` of the config file; `blob` is `null` without one |

To release a version you chose yourself, pass it to `chagg release`: `chagg release 1.4.0 --push`. With `release.v-prefix: auto`, a version given without `v` follows the latest stable tag, so in a repository tagged `v1.3.0` this creates `v1.4.0`.

Use `-q` / `--quiet` to suppress informational messages in scripts.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | General error (I/O failure, git error, failed push, shallow clone) |
| `2` | Validation error (malformed entry, unknown command or flag, invalid flag value, not in a Git repository) |
| `3` | Conflict (tag or entry already exists, uncommitted changes) |

`chagg check` warns about keys it doesn't know, in entries and in `.chagg.yaml`, such as `bmup: major`. A warning does not change the exit code. In JSON they are in `warnings` of an entry and in `config_warnings`.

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
| Moving to chagg, from Changesets, Changie or a `CHANGELOG.md` | [chagg.dev/docs/migration](https://chagg.dev/docs/migration) |
| chagg and other changelog tools | [chagg.dev/docs/comparison](https://chagg.dev/docs/comparison) |
| Web App | [chagg.dev/docs/web-dashboard](https://chagg.dev/docs/web-dashboard) |
| GitHub App | [chagg.dev/docs/github-app](https://chagg.dev/docs/github-app) |
| Releasing and Publishing | [chagg.dev/docs/release-requests](https://chagg.dev/docs/release-requests) |
| Webhooks | [chagg.dev/docs/webhooks](https://chagg.dev/docs/webhooks) |
| Embedding | [chagg.dev/docs/embedding](https://chagg.dev/docs/embedding) |

## GitHub Action

The [`chagg-github-actions`](https://github.com/codested/chagg-github-actions) provides a composite action for each step:

- **CI** — validates entries on every push/PR, posts changelog preview comments
- **Release** — generates changelogs on version tag push, exposes `changelog`, `version`, `module` and `module_dir` outputs
- **Tag** — tags the commit someone released with the **Release** button in chagg
- **Deploy** — tells chagg that a version is deployed
- **Sync** — uploads the full changelog history to chagg

With the [chagg GitHub App](https://chagg.dev/docs/github-app) the uploads need no API key: set `github_app: true`.

## Community

- [Contributing](CONTRIBUTING.md)
- [Code of Conduct](CODE_OF_CONDUCT.md)
- [Report an issue](https://github.com/codested/chagg/issues)
