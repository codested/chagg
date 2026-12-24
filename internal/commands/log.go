package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
	"github.com/urfave/cli/v3"
)

func LogCommand() *cli.Command {
	return &cli.Command{
		Name:      "log",
		Aliases:   []string{"l"},
		Usage:     "List change entries",
		ArgsUsage: "[version]",
		Description: "Lists staging changes (since the last release) by default. " +
			"Pass a version tag (e.g. v1.2.3) to inspect a specific release.",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "format",
				Usage: "Output format: text, json",
				Value: "text",
			},
			&cli.BoolFlag{
				Name:  "version-hints",
				Usage: "Show latest and next calculated release tag hints for staging view",
				Value: true,
			},
			&cli.StringFlag{
				Name:  "audience",
				Usage: "Show only entries for this audience (e.g. public)",
			},
			&cli.StringFlag{
				Name:  "component",
				Usage: "Show only entries for this component",
			},
			&cli.StringFlag{
				Name:  "type",
				Usage: changeentry.DefaultTypeRegistry().TypeFlagUsage(),
			},
			&cli.IntFlag{
				Name:  "preview-length",
				Usage: "Maximum preview length for each log entry message",
				Value: 80,
			},
		},
		Action: logAction,
	}
}

func logAction(_ context.Context, cmd *cli.Command) error {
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

	filter := changelog.FilterOptions{
		Audience:  cmd.String("audience"),
		Component: cmd.String("component"),
		Type:      cmd.String("type"),
	}

	cl, loadErr := changelog.LoadChangeLog(repoRoot, module, filter)
	if loadErr != nil {
		return loadErr
	}

	version := strings.TrimSpace(cmd.Args().Get(0))

	isStaging := version == "" || strings.EqualFold(version, "staging")
	var view *changelog.ChangeLog
	var hints versionHints
	if isStaging {
		view = changelog.StagingOnly(cl)
		tags, err := gitutil.ListSemVerTags(repoRoot, module.TagPrefix)
		if err != nil {
			return err
		}
		full, err := withoutFilter(cl, repoRoot, module, filter)
		if err != nil {
			return err
		}
		hints = computeVersionHints(module, tags, full)
	} else {
		view = changelog.VersionOnly(cl, version)
	}

	format := strings.ToLower(strings.TrimSpace(cmd.String("format")))
	switch format {
	case "json":
		var jsonHints *changelog.LogHints
		if isStaging {
			jsonHints = &changelog.LogHints{LatestTag: hints.latest}
			if hints.hasStaging {
				jsonHints.NextTag = hints.next
			}
		}
		return changelog.RenderLogJSON(view, repoRoot, jsonHints, os.Stdout)
	case "text", "":
		if isStaging && cmd.Bool("version-hints") {
			if err := hints.render(os.Stdout); err != nil {
				return err
			}
		}
		return changelog.RenderLog(view, repoRoot, cmd.Int("preview-length"), os.Stdout)
	default:
		return changeentry.NewValidationError("format", fmt.Sprintf("unsupported format %q (use text or json)", cmd.String("format")))
	}
}

// versionHints are the latest stable tag, or "none", and the tag `chagg release`
// would create, or "".
type versionHints struct {
	latest     string
	next       string
	hasStaging bool // false when next only promotes prereleases
}

func computeVersionHints(module changeentry.ModuleConfig, tags []semver.Tag, cl *changelog.ChangeLog) versionHints {
	hints := versionHints{latest: "none", hasStaging: stagingCount(cl) > 0}
	if latest, ok := semver.LatestStable(tags); ok {
		hints.latest = latest.Name
	}
	if next, withVPrefix, ok := nextStableVersion(module, tags, cl); ok {
		hints.next = module.TagPrefix + next.String(withVPrefix)
	}
	return hints
}

func (h versionHints) render(w io.Writer) error {
	next := h.next
	switch {
	case next == "":
		next = "none (no staging changes)"
	case !h.hasStaging:
		next += " (changes of prereleases only)"
	}
	_, err := fmt.Fprintf(w, "Latest stable tag: %s\nNext calculated tag: %s\n\n", h.latest, next)
	return err
}
