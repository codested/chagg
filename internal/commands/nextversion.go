package commands

import (
	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/semver"
)

// defaultInitialVersion is the first version when a module has no stable tag
// yet and nobody is asked (non-interactive runs, hints, JSON output).
const defaultInitialVersion = "0.1.0"

// unreleasedEntries returns the entries no stable release has: the staging
// changes, and those that were only in prereleases so far. bases are the
// versions of these prereleases.
func unreleasedEntries(cl *changelog.ChangeLog) (entries []changelog.EntryWithMeta, bases []semver.SemVersion) {
	for _, g := range cl.Groups {
		if g.IsStaging() {
			entries = append(entries, g.Entries()...)
		}
		if !g.IsPreRelease() {
			continue
		}
		found := false
		for _, e := range g.Entries() {
			if e.StableVersion == "" {
				entries = append(entries, e)
				found = true
			}
		}
		if found {
			bases = append(bases, g.Tag.Version.Core())
		}
	}
	return entries, bases
}

// stagingCount returns the number of entries no release has, also no prerelease.
func stagingCount(cl *changelog.ChangeLog) int {
	n := 0
	for _, g := range cl.Groups {
		if g.IsStaging() {
			n += g.TotalEntries()
		}
	}
	return n
}

// nextStableVersion computes the version that `chagg release` (without an
// explicit version) creates from cl, which must have all releases: the latest
// stable tag bumped by the highest bump level of the entries no stable release
// has (per-entry --bump first, then the type's default), or 0.1.0 when there is
// no stable tag. After a prerelease it is at least that prerelease's version, so
// 2.0.0 follows 2.0.0-beta.1. withVPrefix follows the tag history and the
// release.v-prefix policy. ok is false when there is nothing to release.
func nextStableVersion(module changeentry.ModuleConfig, tags []semver.Tag, cl *changelog.ChangeLog) (version semver.SemVersion, withVPrefix bool, ok bool) {
	entries, bases := unreleasedEntries(cl)
	if len(entries) == 0 {
		return semver.SemVersion{}, false, false
	}

	latest, hasLatest := semver.LatestStable(tags)
	switch {
	case hasLatest:
		version = semver.Bump(latest.Version, detectBumpLevel(entries, module.Types))
	case len(bases) == 0:
		version, _, _ = semver.ParseSemVersion(defaultInitialVersion)
	}
	for _, base := range bases {
		if semver.CompareSemVersion(base, version) > 0 {
			version = base
		}
	}

	return version, releaseVPrefix(module, tags, false), true
}

// tagsHaveVPrefix reports whether the latest stable tag starts with "v"; without
// one, whether the latest prerelease does.
func tagsHaveVPrefix(tags []semver.Tag) bool {
	latest, ok := semver.LatestStable(tags)
	if !ok && len(tags) > 0 {
		latest = tags[len(tags)-1]
	}
	return latest.HasVPrefix
}

// releaseVPrefix reports whether the version in a release tag starts with "v".
// The release.v-prefix policies "always" and "never" decide it alone; with
// "auto" it does when the version was typed with one or the tags have it.
func releaseVPrefix(module changeentry.ModuleConfig, tags []semver.Tag, typedWithV bool) bool {
	switch module.Release.VPrefix {
	case "always":
		return true
	case "never":
		return false
	default:
		return typedWithV || tagsHaveVPrefix(tags)
	}
}

// annotateStagingVersion sets NextVersion and NextTag on the staging group of
// out, computed from full: the changelog with all releases and entries, so
// filters do not change the version.
func annotateStagingVersion(out *changelog.ChangeLog, full *changelog.ChangeLog, module changeentry.ModuleConfig, tags []semver.Tag) {
	version, withVPrefix, ok := nextStableVersion(module, tags, full)
	if !ok {
		return
	}
	for i := range out.Groups {
		if out.Groups[i].IsStaging() {
			out.Groups[i].NextVersion = version.String(false)
			out.Groups[i].NextTag = module.TagPrefix + version.String(withVPrefix)
		}
	}
}
