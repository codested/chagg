package changelog

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
)

// ErrShallowClone says that the history needed to assign entries to releases is
// missing.
var ErrShallowClone = errors.New("this is a shallow clone, so chagg can't tell which release a change belongs to; " +
	"fetch the full history with 'git fetch --unshallow --tags' (in GitHub Actions: actions/checkout with 'fetch-depth: 0')")

// LoadChangeLog reads every .md file from changesDir, resolves each file's
// version using git tags discovered at repoRoot, applies filter, and returns
// the fully grouped changelog.
//
// When git is unavailable, all entries are assigned to the staging bucket.
// When git is available but tag metadata cannot be read, an error is returned.
// File-system errors are returned as-is. A shallow clone is an ErrShallowClone.
func LoadChangeLog(repoRoot string, module changeentry.ModuleConfig, filter FilterOptions) (*ChangeLog, error) {
	slog.Info("loading changelog", "module", module.Name, "changesDir", module.ChangesDir, "tagPrefix", module.TagPrefix)
	if gitutil.IsShallow(repoRoot) {
		return nil, ErrShallowClone
	}
	tags, err := gitutil.ListSemVerTags(repoRoot, module.TagPrefix)
	if err != nil {
		return nil, fmt.Errorf("load version tags: %w", err)
	}

	entries, invalidEntries, err := loadEntries(repoRoot, module, tags)
	if err != nil {
		return nil, err
	}

	if len(invalidEntries) > 0 {
		return nil, invalidEntriesError(invalidEntries)
	}

	entries = applyFilter(entries, filter)
	slog.Info("changelog loaded", "module", module.Name, "entries", len(entries), "tags", len(tags))

	cl := buildChangeLog(entries, tags, module)
	cl.Module = module
	cl.InvalidEntries = invalidEntries
	return cl, nil
}

// StagingOnly returns a changelog that contains only the staging group.
func StagingOnly(cl *ChangeLog) *ChangeLog {
	for _, g := range cl.Groups {
		if g.IsStaging() {
			return &ChangeLog{Module: cl.Module, Groups: []VersionGroup{g}}
		}
	}
	return &ChangeLog{Module: cl.Module}
}

// VersionOnly returns a changelog that contains only the named version group.
// Version matching is case-insensitive and tolerates a leading "v" on either side.
func VersionOnly(cl *ChangeLog, version string) *ChangeLog {
	for _, g := range cl.Groups {
		if versionMatches(g.Version, version) {
			return &ChangeLog{Module: cl.Module, Groups: []VersionGroup{g}}
		}
	}
	return &ChangeLog{Module: cl.Module}
}

// VersionFilterOptions controls which version groups are retained after loading.
//
// Evaluation order:
//  1. OnlyStaging: keep only the staging group.
//  2. Since: keep staging (when ShowStaging) + every version >= Since.
//  3. N + ShowStaging: keep up to N tagged versions newest-first, plus staging when ShowStaging.
//     N = 0 means unlimited.
type VersionFilterOptions struct {
	N           int    // max tagged releases to include (0 = all)
	ShowStaging bool   // include staging group
	OnlyStaging bool   // include only staging group
	Since       string // lower version boundary (inclusive)
}

// ApplyVersionFilter restricts the changelog according to opts.
func ApplyVersionFilter(cl *ChangeLog, opts VersionFilterOptions) *ChangeLog {
	if opts.OnlyStaging {
		return StagingOnly(cl)
	}

	if opts.Since != "" {
		var filtered []VersionGroup
		for _, g := range cl.Groups {
			if g.IsStaging() {
				if opts.ShowStaging {
					filtered = append(filtered, g)
				}
				continue
			}
			filtered = append(filtered, g)
			if versionMatches(g.Version, opts.Since) {
				break
			}
		}
		return &ChangeLog{Module: cl.Module, Groups: filtered}
	}

	var filtered []VersionGroup
	tagCount := 0
	for _, g := range cl.Groups {
		if g.IsStaging() {
			if opts.ShowStaging {
				filtered = append(filtered, g)
			}
			continue
		}
		if opts.N == 0 || tagCount < opts.N {
			filtered = append(filtered, g)
			tagCount++
		}
	}
	return &ChangeLog{Module: cl.Module, Groups: filtered}
}

// loadEntries walks changesDir, parses each .md file, and resolves version info.
func loadEntries(repoRoot string, module changeentry.ModuleConfig, tags []semver.Tag) ([]EntryWithMeta, []InvalidEntry, error) {
	changesDir := module.ChangesDir
	if _, statErr := os.Stat(changesDir); os.IsNotExist(statErr) {
		return nil, nil, nil
	}

	paths, err := collectChangeEntryPaths(changesDir)
	if err != nil {
		return nil, nil, err
	}

	// Parse all entries first, collecting valid paths for the batch git lookup.
	type parsedEntry struct {
		path  string
		entry changeentry.Entry
	}

	var parsed []parsedEntry
	invalidEntries := make([]InvalidEntry, 0)
	for _, path := range paths {
		contentBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, nil, fmt.Errorf("read %s: %w", path, readErr)
		}

		entry, errs := changeentry.ParseEntry(string(contentBytes), path, module)
		if len(errs) > 0 {
			invalidEntries = append(invalidEntries, InvalidEntry{Path: path, Errors: errs})
			continue
		}
		parsed = append(parsed, parsedEntry{path: path, entry: entry})
	}

	// Batch git lookup: single subprocess call for all valid files.
	validPaths := make([]string, len(parsed))
	for i, p := range parsed {
		validPaths[i] = p.path
	}
	batchMeta, err := gitutil.FileAddedMetaMany(repoRoot, validPaths)
	if err != nil {
		return nil, nil, err
	}

	releases, err := LoadReleases(repoRoot, tags)
	if err != nil {
		return nil, nil, err
	}

	entries := make([]EntryWithMeta, 0, len(parsed))
	for _, p := range parsed {
		meta, hasGit := batchMeta[p.path]
		version, stable := releases.Resolve(p.entry, meta.AddedCommitHash)
		slog.Debug("resolved entry version", "file", filepath.Base(p.path), "version", version)

		entries = append(entries, EntryWithMeta{
			Entry:            p.entry,
			Module:           module,
			Path:             p.path,
			AddedAt:          meta.AddedAt,
			AddedCommitHash:  meta.AddedCommitHash,
			OriginalFilename: meta.OriginalFilename,
			HasGit:           hasGit,
			Version:          version,
			StableVersion:    stable,
		})
	}

	return entries, invalidEntries, nil
}

func collectChangeEntryPaths(changesDir string) ([]string, error) {
	paths := make([]string, 0)

	err := filepath.WalkDir(changesDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		paths = append(paths, path)
		return nil
	})

	return paths, err
}

func invalidEntriesError(invalidEntries []InvalidEntry) error {
	first := invalidEntries[0]
	firstMessage := "unknown validation error"
	if len(first.Errors) > 0 {
		firstMessage = first.Errors[0].Error()
	}

	return changeentry.NewValidationError(
		"changes",
		fmt.Sprintf(
			"found %d invalid change %s (first: %s: %s). Run `chagg check` for details",
			len(invalidEntries),
			pluralizeCount(len(invalidEntries), "entry", "entries"),
			first.Path,
			firstMessage,
		),
	)
}

func pluralizeCount(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func buildChangeLog(entries []EntryWithMeta, tags []semver.Tag, module changeentry.ModuleConfig) *ChangeLog {
	groupMap := make(map[string][]EntryWithMeta)
	for _, e := range entries {
		groupMap[e.Version] = append(groupMap[e.Version], e)
		if e.StableVersion != "" && e.StableVersion != e.Version {
			groupMap[e.StableVersion] = append(groupMap[e.StableVersion], e)
		}
	}

	var groups []VersionGroup

	// Staging first.
	if stagingEntries, ok := groupMap["staging"]; ok {
		groups = append(groups, buildVersionGroup("staging", nil, stagingEntries, module))
	}

	// Tagged versions, newest → oldest (tags slice is oldest → newest).
	tagSet := make(map[string]bool, len(tags))
	for i := len(tags) - 1; i >= 0; i-- {
		tag := tags[i]
		tagSet[tag.Name] = true
		if tagEntries, ok := groupMap[tag.Name]; ok {
			groups = append(groups, buildVersionGroup(tag.Name, new(tag), tagEntries, module))
		}
	}

	// Pinned-but-untagged versions (release: points to a version not yet released).
	tagSet["staging"] = true
	var untagged []string
	for version := range groupMap {
		if !tagSet[version] {
			untagged = append(untagged, version)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(untagged))) // deterministic ordering
	for _, version := range untagged {
		groups = append(groups, buildVersionGroup(version, nil, groupMap[version], module))
	}

	return &ChangeLog{Groups: groups}
}

func buildVersionGroup(version string, tag *semver.Tag, entries []EntryWithMeta, module changeentry.ModuleConfig) VersionGroup {
	// Sort: rank desc (higher first), then addedAt desc, then path asc (deterministic).
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Entry.Rank != entries[j].Entry.Rank {
			return entries[i].Entry.Rank > entries[j].Entry.Rank
		}
		if !entries[i].AddedAt.Equal(entries[j].AddedAt) {
			return entries[i].AddedAt.After(entries[j].AddedAt)
		}
		return entries[i].Path < entries[j].Path
	})

	typeMap := make(map[changeentry.ChangeType][]EntryWithMeta)
	for _, e := range entries {
		typeMap[e.Entry.Type] = append(typeMap[e.Entry.Type], e)
	}

	// Build type groups in the order defined by the module's type registry.
	var typeGroups []TypeGroup
	for _, def := range module.Types.Definitions() {
		if typeEntries, ok := typeMap[def.ID]; ok {
			typeGroups = append(typeGroups, TypeGroup{
				ChangeType: def.ID,
				Title:      def.Title,
				Entries:    typeEntries,
			})
		}
	}

	return VersionGroup{
		Version:    version,
		Tag:        tag,
		TypeGroups: typeGroups,
	}
}

func applyFilter(entries []EntryWithMeta, filter FilterOptions) []EntryWithMeta {
	if filter.Audience == "" && filter.Component == "" && filter.Type == "" {
		return entries
	}

	result := make([]EntryWithMeta, 0, len(entries))
	for _, e := range entries {
		if filter.Audience != "" && !containsIgnoreCase(e.Entry.Audience, filter.Audience) {
			continue
		}
		if filter.Component != "" && !containsIgnoreCase(e.Entry.Component, filter.Component) {
			continue
		}
		if filter.Type != "" && !strings.EqualFold(string(e.Entry.Type), filter.Type) {
			continue
		}
		result = append(result, e)
	}

	return result
}

func containsIgnoreCase(slice []string, value string) bool {
	for _, s := range slice {
		if strings.EqualFold(s, value) {
			return true
		}
	}
	return false
}

// versionMatches compares two version strings, tolerating a leading "v" on
// either side (e.g. "v1.2.3" and "1.2.3" are considered equal).
func versionMatches(a, b string) bool {
	if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) {
		return true
	}

	aVersion, _, aErr := semver.ParseSemVersion(semverFromTag(a))
	bVersion, _, bErr := semver.ParseSemVersion(semverFromTag(b))
	if aErr != nil || bErr != nil {
		return strings.EqualFold(stripV(semverFromTag(a)), stripV(semverFromTag(b)))
	}

	return semver.CompareSemVersion(aVersion, bVersion) == 0
}

func stripV(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func semverFromTag(value string) string {
	trimmed := strings.TrimSpace(value)
	index := strings.LastIndex(trimmed, "/")
	if index == -1 {
		return trimmed
	}

	candidate := trimmed[index+1:]
	if _, _, err := semver.ParseSemVersion(candidate); err == nil {
		return candidate
	}

	return trimmed
}
