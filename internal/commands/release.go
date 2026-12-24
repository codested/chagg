package commands

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
	"github.com/urfave/cli/v3"
)

func ReleaseCommand() *cli.Command {
	return &cli.Command{
		Name:      "release",
		Aliases:   []string{"r", "rel"},
		Usage:     "Create the next release tag from staging changes",
		ArgsUsage: "[version]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "dry-run",
				Usage: "Compute the next version without creating a tag",
			},
			&cli.BoolFlag{
				Name:  "version-only",
				Usage: "Print only the computed version and exit",
			},
			&cli.BoolFlag{
				Name:  "push",
				Usage: "Push the created tag to origin",
			},
			&cli.StringFlag{
				Name:  "pre",
				Usage: "Optional pre-release channel, e.g. beta, staging, preprod",
			},
			&cli.StringFlag{
				Name:  "build",
				Usage: "Optional build metadata, e.g. build.42",
			},
		},
		Action: releaseAction,
	}
}

var semverIdentifierPattern = regexp.MustCompile(`^[0-9A-Za-z.-]+$`)

func releaseAction(_ context.Context, cmd *cli.Command) error {
	mode, err := resolveReleaseMode(cmd)
	if err != nil {
		return err
	}
	quiet := cmd.Root().Bool("quiet")

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	repoRoot, err := gitutil.RequireGitRoot(cwd)
	if err != nil {
		return err
	}

	changesDir, err := changeentry.ResolveChangesDirectory(cwd)
	if err != nil {
		return err
	}

	module, err := changeentry.ResolveModuleForChangesDir(repoRoot, changesDir)
	if err != nil {
		return err
	}

	// Apply config-driven auto-push when --push was not explicitly given.
	// push-release-tag = true in any config layer triggers an automatic push
	// after the tag is created, without requiring the --push flag.
	applyConfigPushOverride(cmd, &mode, module.GitWrite)

	if mode.willCreateTag && !module.GitWrite.AllowsReleaseTag() {
		return changeentry.NewValidationError("config", "release tag creation is disabled by git-write policy")
	}
	// Push is gated only by the global kill-switch. push-release-tag controls
	// automatic push behaviour, not whether --push is permitted.
	if mode.pushTag && !module.GitWrite.Enabled {
		return changeentry.NewValidationError("config", "git write operations are disabled by git-write policy")
	}

	if mode.requiresGitWrites() {
		if err := ensureCleanWorkingTree(repoRoot); err != nil {
			return err
		}
		if err := ensureNoPendingPush(repoRoot); err != nil {
			return err
		}
	}

	version, err := parseVersionRequest(cmd.Args().Get(0), cmd.String("pre"), cmd.String("build"))
	if err != nil {
		return err
	}

	cl, err := changelog.LoadChangeLog(repoRoot, module, changelog.FilterOptions{})
	if err != nil {
		return err
	}

	tags, err := gitutil.ListSemVerTags(repoRoot, module.TagPrefix)
	if err != nil {
		return err
	}
	// Also without new entries: asked for again, a version is not created.
	if version.explicit != nil && version.preLabel == "" && !mode.versionOnly {
		explicit := *version.explicit
		if version.build != "" {
			explicit.Build = version.build
		}
		withV := applyVPrefixPolicy(module.Release.VPrefix, version.withV || tagsHaveVPrefix(tags))
		if err := ensureNewTag(repoRoot, module.TagPrefix+explicit.String(withV)); err != nil {
			return err
		}
	}

	// A stable release takes everything no stable release has, so also what was
	// only in prereleases.
	unreleased, bases := unreleasedEntries(cl)
	staging := stagingCount(cl)
	if len(unreleased) == 0 {
		mode.info(quiet, "No staging changes found. Nothing to release.\n")
		return nil
	}

	var nextVersion semver.SemVersion
	var withVPrefix bool
	_, hasStableTag := semver.LatestStable(tags)

	if version.explicit != nil {
		nextVersion = *version.explicit
		withVPrefix = version.withV || tagsHaveVPrefix(tags)
	} else if !hasStableTag && len(bases) == 0 {
		// Asked on stderr: stdout may be only the version.
		enteredVersion, promptErr := promptFirstVersion(os.Stdin, os.Stderr, isInteractiveStdin(), quiet)
		if promptErr != nil {
			return promptErr
		}

		parsedVersion, hasVP, parseErr := semver.ParseSemVersion(enteredVersion)
		if parseErr != nil {
			return changeentry.NewValidationError("version", fmt.Sprintf("invalid SemVer version: %q", enteredVersion))
		}
		nextVersion = parsedVersion
		withVPrefix = hasVP
	} else {
		nextVersion, withVPrefix, _ = nextStableVersion(module, tags, cl)
	}

	// Apply release.v-prefix policy override ("auto" keeps the value from tag
	// history or user input).
	withVPrefix = applyVPrefixPolicy(module.Release.VPrefix, withVPrefix)

	if version.preLabel != "" {
		nextVersion = semver.NextPreReleaseLabelVersion(nextVersion, version.preLabel, tags)
		// Another number of a channel needs something new. The first one may
		// have the same changes as another channel, such as rc.1 after beta.3.
		if staging == 0 && nextVersion.PreRelease != version.preLabel+".1" {
			mode.info(quiet, "No changes since the last %s prerelease. Nothing to release.\n", version.preLabel)
			return nil
		}
	}

	if version.build != "" {
		nextVersion.Build = version.build
	}

	versionText := nextVersion.String(withVPrefix)
	tagName := module.TagPrefix + versionText

	if mode.versionOnly {
		fmt.Println(versionText)
		return nil
	}

	if err := ensureNewTag(repoRoot, tagName); err != nil {
		return err
	}

	// Determine alias tags (before dryRun block so dry-run can report them too).
	createAliases, aliasErr := resolveAliasTags(repoRoot, module)
	if aliasErr != nil {
		return aliasErr
	}
	var majorAlias, minorAlias string
	if createAliases && nextVersion.PreRelease == "" {
		vStr := ""
		if withVPrefix {
			vStr = "v"
		}
		majorAlias = fmt.Sprintf("%s%s%d", module.TagPrefix, vStr, nextVersion.Major)
		minorAlias = fmt.Sprintf("%s%s%d.%d", module.TagPrefix, vStr, nextVersion.Major, nextVersion.Minor)
	}

	content := releaseContent(nextVersion.IsPreRelease(), staging, len(unreleased))
	if mode.dryRun {
		if !quiet {
			fmt.Printf("Dry-run: would create local tag %s%s from %s.\n", tagName, moduleClause(module.Name), content)
			if majorAlias != "" {
				fmt.Printf("Dry-run: would create/update alias tags %s and %s.\n", majorAlias, minorAlias)
			}
			if module.GitWrite.ReleasePush {
				fmt.Printf("Dry-run: would push tag with: git push origin %s (auto-push from config)\n", tagName)
			}
		}
		return nil
	}

	if err = createLocalTag(repoRoot, tagName); err != nil {
		return err
	}

	// Create alias tags locally.
	if majorAlias != "" {
		if err := createOrUpdateLocalTag(repoRoot, majorAlias); err != nil {
			return err
		}
		if err := createOrUpdateLocalTag(repoRoot, minorAlias); err != nil {
			return err
		}
	}

	if !quiet {
		fmt.Printf("Created local tag %s%s from %s.\n", tagName, moduleClause(module.Name), content)
		if majorAlias != "" {
			fmt.Printf("Created/updated alias tags %s and %s.\n", majorAlias, minorAlias)
		}
	}

	if mode.pushTag {
		if err := pushTag(repoRoot, tagName); err != nil {
			return fmt.Errorf("the tag %[1]s was created but not pushed: %[2]w\n\nPush it with 'git push origin %[1]s', or remove it with 'git tag -d %[1]s'", tagName, err)
		}
		if majorAlias != "" {
			if err := pushTagForce(repoRoot, majorAlias); err != nil {
				return err
			}
			if err := pushTagForce(repoRoot, minorAlias); err != nil {
				return err
			}
			if !quiet {
				fmt.Printf("Pushed alias tags %s and %s to origin.\n", majorAlias, minorAlias)
			}
		}
		if !quiet {
			fmt.Printf("Pushed tag %s to origin.\n", tagName)
		}
		return nil
	}

	if !quiet {
		fmt.Println("Tag was created locally and was not pushed.")
		fmt.Printf("To push it, run:\n\n  git push origin %s\n", tagName)
	}

	return nil
}

// releaseContent describes the entries of a release for its messages.
func releaseContent(isPreRelease bool, staging, unreleased int) string {
	if isPreRelease && staging == 0 {
		return "the entries of the last prerelease"
	}
	if isPreRelease || staging == unreleased {
		return fmt.Sprintf("%d staging %s", staging, pluralize(staging, "entry", "entries"))
	}
	return fmt.Sprintf("%d %s, %d of them from prereleases",
		unreleased, pluralize(unreleased, "entry", "entries"), unreleased-staging)
}

type releaseMode struct {
	dryRun        bool
	versionOnly   bool
	pushTag       bool
	willCreateTag bool
}

func resolveReleaseMode(cmd *cli.Command) (releaseMode, error) {
	mode := releaseMode{
		dryRun:      cmd.Bool("dry-run"),
		versionOnly: cmd.Bool("version-only"),
		pushTag:     cmd.Bool("push"),
	}

	if mode.versionOnly && mode.pushTag {
		return releaseMode{}, changeentry.NewValidationError("flags", "--version-only cannot be combined with --push")
	}
	if mode.versionOnly && mode.dryRun {
		return releaseMode{}, changeentry.NewValidationError("flags", "--version-only cannot be combined with --dry-run")
	}
	if mode.dryRun && mode.pushTag {
		return releaseMode{}, changeentry.NewValidationError("flags", "--dry-run cannot be combined with --push")
	}

	mode.willCreateTag = !mode.dryRun && !mode.versionOnly
	return mode, nil
}

// applyConfigPushOverride sets mode.pushTag when the git-write policy has
// ReleasePush enabled and the user did not explicitly pass --push. It is a
// no-op in dry-run and version-only modes (where willCreateTag is already
// false) and when the caller has already set --push explicitly.
func applyConfigPushOverride(cmd *cli.Command, mode *releaseMode, policy changeentry.GitWritePolicy) {
	if !cmd.IsSet("push") && mode.willCreateTag && policy.ReleasePush {
		mode.pushTag = true
	}
}

// info prints a message that is not the result. With --version-only stdout has
// the version and nothing else.
func (m releaseMode) info(quiet bool, format string, args ...any) {
	if quiet {
		return
	}
	w := os.Stdout
	if m.versionOnly {
		w = os.Stderr
	}
	_, _ = fmt.Fprintf(w, format, args...)
}

func (m releaseMode) requiresGitWrites() bool {
	return m.willCreateTag || m.pushTag
}

func detectBumpLevel(entries []changelog.EntryWithMeta, registry changeentry.TypeRegistry) int {
	level := semver.BumpPatch
	for _, entry := range entries {
		level = max(level, effectiveBumpInt(entry.Entry, registry))
	}
	return level
}

// effectiveBumpInt returns the resolved integer bump level for a single entry.
// It respects an explicit Bump override, falling back to the type-based default
// from the provided registry.
func effectiveBumpInt(entry changeentry.Entry, registry changeentry.TypeRegistry) int {
	bump := entry.Bump
	if bump == "" {
		bump = registry.DefaultBumpLevel(entry.Type)
	}
	switch bump {
	case changeentry.BumpLevelMajor:
		return semver.BumpMajor
	case changeentry.BumpLevelMinor:
		return semver.BumpMinor
	default:
		return semver.BumpPatch
	}
}

func promptFirstVersion(input *os.File, output *os.File, interactive, quiet bool) (string, error) {
	const defaultVersion = defaultInitialVersion
	if !interactive {
		if !quiet {
			_, _ = fmt.Fprintf(output, "No stable SemVer tag found. Using default initial release version %s (non-interactive).\n", defaultVersion)
		}
		return defaultVersion, nil
	}

	reader := bufio.NewReader(input)
	_, _ = fmt.Fprintf(output, "No stable SemVer tag found. Enter initial release version [%s]: ", defaultVersion)
	line, err := reader.ReadString('\n')
	if err != nil {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			return defaultVersion, nil
		}
		return trimmed, nil
	}

	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return defaultVersion, nil
	}

	return trimmed, nil
}

func ensureNewTag(repoRoot, tagName string) error {
	if _, err := gitutil.RunGit(repoRoot, "rev-parse", "--quiet", "--verify", "refs/tags/"+tagName); err == nil {
		return changeentry.NewConflictError(fmt.Sprintf("tag already exists: %s", tagName))
	}
	return nil
}

func createLocalTag(repoRoot string, version string) error {
	if _, err := gitutil.RunGit(repoRoot, "tag", version); err != nil {
		return fmt.Errorf("create git tag %s: %w", version, err)
	}
	return nil
}

func pushTag(repoRoot string, version string) error {
	_, err := gitutil.RunGit(repoRoot, "push", "origin", version)
	return err
}

// resolveAliasTags returns true when alias (major and major.minor) tags
// should be created alongside the full semver release tag.
func resolveAliasTags(repoRoot string, module changeentry.ModuleConfig) (bool, error) {
	switch module.Release.AliasTags {
	case "always":
		return true, nil
	case "never":
		return false, nil
	default: // "auto"
		return gitutil.HasAbbreviatedVersionTags(repoRoot, module.TagPrefix)
	}
}

// createOrUpdateLocalTag creates a git tag, force-updating it if it already exists.
// Alias tags are expected to move with each release.
func createOrUpdateLocalTag(repoRoot, tagName string) error {
	if _, err := gitutil.RunGit(repoRoot, "tag", "-f", tagName); err != nil {
		return fmt.Errorf("create/update git tag %s: %w", tagName, err)
	}
	return nil
}

// pushTagForce force-pushes a tag to origin, needed for alias tags that move
// with each release.
func pushTagForce(repoRoot, tagName string) error {
	if _, err := gitutil.RunGit(repoRoot, "push", "origin", "-f", tagName); err != nil {
		return fmt.Errorf("push git tag %s: %w", tagName, err)
	}
	return nil
}

// ensureNoPendingPush returns an error when the current branch has local
// commits that have not been pushed to its upstream tracking branch. A tag
// created on an unpushed commit would be unreachable on the remote after
// pushing the tag alone.
//
// The check is silently skipped when there is no upstream configured (e.g.
// a local-only branch or a detached HEAD), so it never blocks offline
// workflows.
func ensureNoPendingPush(repoRoot string) error {
	out, err := gitutil.RunGit(repoRoot, "rev-list", "--count", "@{u}..HEAD")
	if err != nil {
		// No upstream tracking branch — nothing to enforce.
		slog.Debug("skipping unpushed-commits check: no upstream branch")
		return nil
	}

	n := strings.TrimSpace(out)
	if n == "0" || n == "" {
		return nil
	}

	return changeentry.NewValidationError("release",
		fmt.Sprintf("current branch has %s unpushed commit(s); push to the upstream branch before releasing so the tag points to a commit the remote already has", n))
}

func ensureCleanWorkingTree(repoRoot string) error {
	out, err := gitutil.RunGit(repoRoot, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("check git working tree: %w", err)
	}

	if strings.TrimSpace(out) != "" {
		return changeentry.NewConflictError("release aborted: uncommitted changes detected; commit, stash, or discard changes before running chagg release")
	}

	return nil
}

// versionRequest is the version asked for with an argument, --pre and --build.
type versionRequest struct {
	explicit *semver.SemVersion // nil: computed from the entries
	withV    bool               // explicit was typed with "v"
	preLabel string
	build    string
}

// parseVersionRequest reads an explicit version, which may be a prerelease such
// as 1.0.0-beta.1, and the --pre and --build flags. One part given twice is an
// error. A version typed without "v" follows the tags of the repository: with
// v1.3.0 in it, 1.4.0 creates v1.4.0.
func parseVersionRequest(version, pre, build string) (versionRequest, error) {
	req := versionRequest{preLabel: strings.TrimSpace(pre), build: strings.TrimSpace(build)}
	if req.preLabel != "" && !semverIdentifierPattern.MatchString(req.preLabel) {
		return req, changeentry.NewValidationError("pre", "--pre must contain only [0-9A-Za-z.-]")
	}
	if req.build != "" && !semverIdentifierPattern.MatchString(req.build) {
		return req, changeentry.NewValidationError("build", "--build must contain only [0-9A-Za-z.-]")
	}

	version = strings.TrimSpace(version)
	if version == "" {
		return req, nil
	}
	parsed, withV, err := semver.ParseSemVersion(version)
	if err != nil {
		return req, changeentry.NewValidationError("version", fmt.Sprintf("invalid SemVer version: %q", version))
	}
	if parsed.PreRelease != "" && req.preLabel != "" {
		return req, changeentry.NewValidationError("version",
			fmt.Sprintf("%s is a prerelease already; leave out --pre", version))
	}
	if parsed.Build != "" && req.build != "" {
		return req, changeentry.NewValidationError("version",
			fmt.Sprintf("%s has build metadata already; leave out --build", version))
	}
	req.explicit, req.withV = &parsed, withV
	return req, nil
}

func pluralize(n int, singular string, plural string) string {
	if n == 1 {
		return singular
	}

	return plural
}
