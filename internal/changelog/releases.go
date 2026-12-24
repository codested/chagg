package changelog

import (
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
)

const stagingVersion = "staging"

// Releases assigns entries to the releases of one module.
type Releases struct {
	tags        []semver.Tag
	first       func(file gitutil.FileHistory) (semver.Tag, bool)
	firstStable func(file gitutil.FileHistory) (semver.Tag, bool)
}

// LoadReleases prepares the releases of a module from its tags, ordered from
// oldest to newest version.
func LoadReleases(repoRoot string, tags []semver.Tag) (*Releases, error) {
	history, err := gitutil.LoadTagHistory(repoRoot, tags)
	if err != nil {
		return nil, err
	}
	return NewReleases(history, tags), nil
}

// NewReleases is LoadReleases with a history that was loaded before, for tags
// that are part of it.
func NewReleases(history *gitutil.TagHistory, tags []semver.Tag) *Releases {
	r := &Releases{tags: tags, first: history.FirstTags(tags)}
	r.firstStable = r.first
	if stable := stableTags(tags); len(stable) < len(tags) {
		r.firstStable = history.FirstTags(stable)
	}
	return r
}

// Resolve returns the release of an entry with this history (empty when it is
// not committed), and the first stable release that has it:
//
//  1. The entry's release: field, matched against the tags with or without "v".
//     It may name a version without a tag so far. An entry pinned to a
//     prerelease is also in the stable release of that version.
//  2. The first tag whose history contains a commit that added the entry. Dates
//     don't matter: a branch may be merged long after its commits were made. A
//     cherry-picked entry has several such commits. One that was reverted before
//     the tag does not count.
//  3. "staging".
//
// stable is "" as long as no stable release has the entry.
func (r *Releases) Resolve(entry changeentry.Entry, history gitutil.FileHistory) (version, stable string) {
	if entry.Release != "" {
		for _, tag := range r.tags {
			if releaseMatchesTag(entry.Release, tag) {
				return tag.Name, r.stableOf(tag)
			}
		}
		return entry.Release, ""
	}

	version = stagingVersion
	if tag, ok := r.first(history); ok {
		version = tag.Name
	}
	if tag, ok := r.firstStable(history); ok {
		stable = tag.Name
	}
	return version, stable
}

// stableOf returns the stable release of the same version as tag, or "".
func (r *Releases) stableOf(tag semver.Tag) string {
	for _, t := range stableTags(r.tags) {
		if t.Version.Core() == tag.Version.Core() {
			return t.Name
		}
	}
	return ""
}

func stableTags(tags []semver.Tag) []semver.Tag {
	var stable []semver.Tag
	for _, tag := range tags {
		if !tag.Version.IsPreRelease() {
			stable = append(stable, tag)
		}
	}
	return stable
}

func releaseMatchesTag(release string, tag semver.Tag) bool {
	trimmed := strings.TrimSpace(release)
	if strings.EqualFold(trimmed, tag.Name) {
		return true
	}

	if strings.EqualFold(trimmed, semverFromTag(tag.Name)) {
		return true
	}

	releaseVersion, _, err := semver.ParseSemVersion(semverFromTag(trimmed))
	if err != nil {
		return false
	}

	return semver.CompareSemVersion(releaseVersion, tag.Version) == 0
}
