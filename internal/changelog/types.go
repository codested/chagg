package changelog

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/semver"
)

// EntryWithMeta pairs a parsed change entry with the metadata derived from
// git history: when the file was first committed and which version it belongs to.
type EntryWithMeta struct {
	Entry            changeentry.Entry
	Module           changeentry.ModuleConfig
	Path             string    // absolute path to the .md file
	AddedAt          time.Time // author date of the commit that first added the file
	AddedCommitHash  string    // commit hash where the file was first introduced
	OriginalFilename string    // filename at first introduction
	HasGit           bool      // false when the file is untracked or git is unavailable
	Version          string    // "staging" or a version tag name / pinned release value

	// StableVersion is the first stable release with this entry. It differs from
	// Version for an entry that was in a prerelease before, and is empty while
	// only prereleases, or none, have it.
	StableVersion string
}

func (e EntryWithMeta) ID() string {
	filename := strings.TrimSpace(e.OriginalFilename)
	if filename == "" {
		filename = filepath.Base(e.Path)
	}

	hash := strings.TrimSpace(e.AddedCommitHash)
	if hash == "" {
		hash = "untracked"
	}

	return filename + "@" + hash
}

// Preview returns the first non-empty line of the entry body with markdown
// formatting stripped (headings, bold, italic, etc.), suitable for
// single-line display.
func (e EntryWithMeta) Preview() string {
	for _, line := range strings.Split(e.Entry.Body, "\n") {
		line = stripMarkdownInline(strings.TrimSpace(line))
		if line != "" {
			return line
		}
	}
	return ""
}

// BodyWithoutPreviewLine returns the body with the first content line removed
// (the line that Preview() extracts). This avoids duplicating the preview
// text inside the body. Returns empty string when nothing remains.
func (e EntryWithMeta) BodyWithoutPreviewLine() string {
	lines := strings.Split(e.Entry.Body, "\n")
	// Find and skip the first non-empty line (the one Preview extracts).
	found := false
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			rest := strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			if rest != "" {
				found = true
			}
			if found {
				return rest
			}
			break
		}
	}
	return ""
}

// stripMarkdownInline removes common markdown inline formatting from a line:
// heading markers (#), bold (**), italic (*), strikethrough (~~), inline code (`).
func stripMarkdownInline(line string) string {
	// Strip leading heading markers.
	line = strings.TrimLeft(line, "#")
	line = strings.TrimSpace(line)

	// Strip bold/italic markers and inline code backticks.
	line = strings.ReplaceAll(line, "**", "")
	line = strings.ReplaceAll(line, "~~", "")
	line = strings.ReplaceAll(line, "*", "")
	line = strings.ReplaceAll(line, "`", "")

	return strings.TrimSpace(line)
}

// TypeGroup holds all entries that share the same change type within one
// version group.
type TypeGroup struct {
	ChangeType changeentry.ChangeType
	Title      string
	Entries    []EntryWithMeta
}

// VersionGroup holds all entries attributed to one version (or staging).
type VersionGroup struct {
	Version    string      // "staging" or a version tag/release name
	Tag        *semver.Tag // nil for staging and pinned-but-untagged versions
	TypeGroups []TypeGroup

	// NextVersion and NextTag are set on the staging group when the caller
	// computed the version `chagg release` would create: the bare SemVer
	// (e.g. 1.3.0) and the full tag name with module prefix and v-prefix
	// (e.g. v1.3.0). Empty otherwise.
	NextVersion string
	NextTag     string
}

// IsStaging reports whether this group contains unreleased changes.
func (g VersionGroup) IsStaging() bool {
	return g.Version == "staging"
}

// VersionTitle returns a display-friendly heading for the version.
// For released versions, it strips a leading "v" prefix so that
// "v1.2.3" becomes "1.2.3" while the raw tag is preserved in Version.
func (g VersionGroup) VersionTitle() string {
	if g.IsStaging() {
		return "Unreleased"
	}
	return strings.TrimPrefix(g.Version, "v")
}

// IsPreRelease reports whether this group is a tagged prerelease.
func (g VersionGroup) IsPreRelease() bool {
	return g.Tag != nil && g.Tag.Version.IsPreRelease()
}

// Entries returns the entries of all types.
func (g VersionGroup) Entries() []EntryWithMeta {
	var entries []EntryWithMeta
	for _, tg := range g.TypeGroups {
		entries = append(entries, tg.Entries...)
	}
	return entries
}

// FormattedDate returns the tag date as an RFC 3339 timestamp, or an empty
// string when the date is unknown.
func (g VersionGroup) FormattedDate() string {
	if g.Tag == nil || g.Tag.CommitDate.IsZero() {
		return ""
	}
	return g.Tag.CommitDate.Format(time.RFC3339)
}

// TotalEntries returns the sum of all entries across all type groups.
func (g VersionGroup) TotalEntries() int {
	n := 0
	for _, tg := range g.TypeGroups {
		n += len(tg.Entries)
	}
	return n
}

// ChangeLog is the full ordered set of version groups.
// Groups are ordered: staging first (when present), then newest tag → oldest.
// The group of a stable release also has the entries of its prereleases, which
// keep their own groups.
type ChangeLog struct {
	Module         changeentry.ModuleConfig
	InvalidEntries []InvalidEntry
	Groups         []VersionGroup

	// ReleaseRule is set when the caller wants it in the JSON output.
	ReleaseRule *ReleaseRule
}

// ReleaseRule says how `chagg release` names the tag of any version at one
// commit: TagPrefix, "v" with VPrefix, version. chagg-service creates release
// tags from it, so it holds results, never settings to interpret.
type ReleaseRule struct {
	Commit    string `json:"commit"`
	TagPrefix string `json:"tag_prefix"`
	VPrefix   bool   `json:"v_prefix"`
	// CreateTag is false when the config forbids chagg to create release tags.
	CreateTag bool `json:"create_tag"`
	// AliasTags is true when a release also moves its X and X.Y tags.
	AliasTags bool `json:"alias_tags"`
	// LatestStableTag is null without a stable release. A newer one can change
	// VPrefix without a new commit.
	LatestStableTag *string           `json:"latest_stable_tag"`
	Config          ReleaseRuleConfig `json:"config"`
}

// ReleaseRuleConfig is the config file the rule was read from. Without one,
// Blob is null and Path the name `chagg init` would give it.
type ReleaseRuleConfig struct {
	Path string  `json:"path"`
	Blob *string `json:"blob"`
}

type InvalidEntry struct {
	Path   string
	Errors []error
}

// FilterOptions controls which entries are retained after loading.
type FilterOptions struct {
	Audience  string // keep only entries whose audience list contains this value
	Component string // keep only entries whose component list contains this value
	Type      string // keep only entries whose type matches this value
}
