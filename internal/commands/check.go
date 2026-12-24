package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
	"github.com/urfave/cli/v3"
)

func CheckCommand() *cli.Command {
	return &cli.Command{
		Name:      "check",
		Aliases:   []string{"c"},
		Usage:     "Validate change entries and show their version attribution",
		ArgsUsage: "[file ...]",
		Description: "Without arguments, validates all change entries in every .changes directory. " +
			"With file arguments (supports glob patterns like *.md), checks only those files " +
			"and shows which release version each entry belongs to, or 'staging' if unreleased. " +
			"Keys chagg doesn't know in entries and in the config are warnings: they don't make the check fail.",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "format",
				Usage: "Output format: text, json",
				Value: "text",
			},
		},
		Action: checkAction,
	}
}

// checkEntry holds the result of validating a single change entry.
type checkEntry struct {
	Status   string   `json:"status"`
	Module   string   `json:"module"`
	Version  string   `json:"version"`
	Path     string   `json:"path"`
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

type checkReport struct {
	SchemaVersion  int          `json:"schema_version"`
	Entries        []checkEntry `json:"entries"`
	ConfigWarnings []string     `json:"config_warnings,omitempty"`
	Summary        struct {
		Total   int `json:"total"`
		Valid   int `json:"valid"`
		Invalid int `json:"invalid"`
	} `json:"summary"`
}

func checkAction(_ context.Context, cmd *cli.Command) error {
	format, err := parseFormat(cmd, "text", "json")
	if err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	repoRoot, err := gitutil.RequireGitRoot(cwd)
	if err != nil {
		return err
	}

	if args := cmd.Args().Slice(); len(args) > 0 {
		return checkFiles(args, repoRoot, format)
	}
	return checkAll(cwd, repoRoot, format)
}

func checkAll(cwd, repoRoot, format string) error {
	results, err := changeentry.CheckAllChangesDirs(cwd)
	if err != nil {
		return err
	}

	sort.SliceStable(results, func(i, j int) bool {
		moduleI := strings.ToLower(results[i].Module.Name)
		moduleJ := strings.ToLower(results[j].Module.Name)
		if moduleI != moduleJ {
			return moduleI < moduleJ
		}
		return results[i].Path < results[j].Path
	})
	return reportCheck(results, repoRoot, format)
}

func checkFiles(patterns []string, repoRoot string, format string) error {
	// Expand glob patterns.
	var paths []string
	for _, pattern := range patterns {
		matches, globErr := filepath.Glob(pattern)
		if globErr != nil {
			return fmt.Errorf("invalid pattern %q: %w", pattern, globErr)
		}
		if len(matches) == 0 {
			// Treat as literal path.
			paths = append(paths, pattern)
		} else {
			paths = append(paths, matches...)
		}
	}

	results := make([]changeentry.CheckResult, 0, len(paths))
	for _, path := range paths {
		absPath, err := filepath.Abs(path)
		if err != nil {
			return err
		}

		// Find the module for this file.
		module, err := changeentry.ResolveModuleForChangesDir(repoRoot, findContainingChangesDir(absPath, repoRoot))
		if err != nil {
			module = changeentry.ModuleConfig{}
		}
		results = append(results, changeentry.CheckEntry(absPath, absPath, module))
	}
	return reportCheck(results, repoRoot, format)
}

// reportCheck prints results in their order.
func reportCheck(results []changeentry.CheckResult, repoRoot, format string) error {
	configWarnings, err := changeentry.ConfigWarnings(repoRoot)
	if err != nil {
		return err
	}
	versionByPath, err := loadVersionsForResults(repoRoot, results)
	if err != nil {
		return err
	}

	entries := make([]checkEntry, 0, len(results))
	for _, result := range results {
		entries = append(entries, newCheckEntry(result, versionByPath[result.Path], repoRoot))
	}
	if format == "json" {
		return renderCheckJSON(entries, configWarnings, os.Stdout)
	}
	return renderCheckText(entries, configWarnings)
}

func newCheckEntry(result changeentry.CheckResult, version, repoRoot string) checkEntry {
	ce := checkEntry{
		Status:   "ok",
		Module:   result.Module.Name,
		Version:  version,
		Path:     result.Path,
		Warnings: result.Warnings,
	}
	if ce.Module == "" {
		ce.Module = "default"
	}
	if ce.Version == "" {
		ce.Version = "staging"
	}
	if rel, err := filepath.Rel(repoRoot, result.Path); err == nil {
		ce.Path = rel
	}
	if !result.Valid() {
		ce.Status = "fail"
		for _, e := range result.Errors {
			ce.Errors = append(ce.Errors, e.Error())
		}
	}
	return ce
}

func renderCheckText(entries []checkEntry, configWarnings []string) error {
	for _, w := range configWarnings {
		fmt.Printf("warn  %s\n", w)
	}
	if len(entries) == 0 {
		fmt.Println("No change entries found.")
		return nil
	}

	var validCount, invalidCount int
	for _, ce := range entries {
		if ce.Status == "ok" {
			validCount++
			fmt.Printf("  ok  [%s] [%s] %s\n", ce.Module, ce.Version, ce.Path)
		} else {
			invalidCount++
			fmt.Printf("FAIL  [%s] [%s] %s\n", ce.Module, ce.Version, ce.Path)
			for _, e := range ce.Errors {
				fmt.Printf("      %s\n", e)
			}
		}
		for _, w := range ce.Warnings {
			fmt.Printf("      warning: %s\n", w)
		}
	}

	total := validCount + invalidCount
	fmt.Println()
	fmt.Printf("Checked %d change %s: %d valid, %d invalid.\n",
		total, pluralise(total, "entry", "entries"), validCount, invalidCount)

	if invalidCount > 0 {
		return changeentry.NewValidationError("", fmt.Sprintf("%d of %d change %s invalid",
			invalidCount, total, pluralise(total, "entry is", "entries are")))
	}
	fmt.Printf("All %d change %s valid.\n", total, pluralise(total, "entry is", "entries are"))
	return nil
}

func renderCheckJSON(entries []checkEntry, configWarnings []string, w *os.File) error {
	report := checkReport{SchemaVersion: 1, Entries: entries, ConfigWarnings: configWarnings}
	var invalidCount int
	for _, e := range entries {
		if e.Status == "ok" {
			report.Summary.Valid++
		} else {
			report.Summary.Invalid++
			invalidCount++
		}
	}
	report.Summary.Total = len(entries)

	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return err
	}

	if invalidCount > 0 {
		return changeentry.NewValidationError("", fmt.Sprintf("%d of %d change %s invalid",
			invalidCount, len(entries), pluralise(len(entries), "entry is", "entries are")))
	}
	return nil
}

// findContainingChangesDir finds the .changes directory that contains the given file.
// Falls back to the repo root .changes if not found.
func findContainingChangesDir(absPath, repoRoot string) string {
	dir := filepath.Dir(absPath)
	for {
		if filepath.Base(dir) == ".changes" {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir || !strings.HasPrefix(dir, repoRoot) {
			break
		}
		dir = parent
	}
	return filepath.Join(repoRoot, ".changes")
}

// loadVersionsForResults returns the release of each result's file. In a shallow
// clone these are "unknown": validating entries needs no history, so this is no
// error, and CI often checks with one.
func loadVersionsForResults(repoRoot string, results []changeentry.CheckResult) (map[string]string, error) {
	versionByPath := make(map[string]string, len(results))
	if len(results) == 0 {
		return versionByPath, nil
	}
	if gitutil.IsShallow(repoRoot) {
		_, _ = fmt.Fprintf(os.Stderr, "The entries are checked, but their versions are unknown: %v\n", changelog.ErrShallowClone)
		for _, r := range results {
			versionByPath[r.Path] = "unknown"
		}
		return versionByPath, nil
	}

	paths := make([]string, len(results))
	tagsByPrefix := make(map[string][]semver.Tag)
	var allTags []semver.Tag
	for i, r := range results {
		paths[i] = r.Path
		if _, ok := tagsByPrefix[r.Module.TagPrefix]; ok {
			continue
		}
		tags, err := gitutil.ListSemVerTags(repoRoot, r.Module.TagPrefix)
		if err != nil {
			return nil, err
		}
		tagsByPrefix[r.Module.TagPrefix] = tags
		allTags = append(allTags, tags...)
	}
	added, err := gitutil.FileAddedMetaMany(repoRoot, paths)
	if err != nil {
		return nil, err
	}
	history, err := gitutil.LoadTagHistory(repoRoot, allTags)
	if err != nil {
		return nil, err
	}

	releasesByPrefix := make(map[string]*changelog.Releases, len(tagsByPrefix))
	for prefix, tags := range tagsByPrefix {
		releasesByPrefix[prefix] = changelog.NewReleases(history, tags)
	}
	for _, r := range results {
		versionByPath[r.Path], _ = releasesByPrefix[r.Module.TagPrefix].Resolve(r.Entry, added[r.Path].AddedCommitHash)
	}
	return versionByPath, nil
}

func pluralise(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// moduleClause returns " for module \"<name>\"" when the module has a name,
// or an empty string for the root module (name == ""). This avoids printing
// 'for module ""' in single-module repositories.
func moduleClause(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(" for module %q", name)
}
