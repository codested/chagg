package commands

import (
	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/semver"
)

// defaultInitialVersion is the first version when a module has no stable tag
// yet and nobody is asked (non-interactive runs, hints, JSON output).
const defaultInitialVersion = "0.1.0"

// nextStagingVersion computes the version that `chagg release` (without an
// explicit version) creates for the staging changes of cl: the latest stable
// tag bumped by the highest bump level of the staging entries (per-entry
// --bump first, then the type's default), or 0.1.0 when there is no stable
// tag. withVPrefix follows the tag history and the release.v-prefix policy.
// ok is false when there are no staging changes.
func nextStagingVersion(module changeentry.ModuleConfig, tags []semver.Tag, cl *changelog.ChangeLog) (version semver.SemVersion, withVPrefix bool, ok bool) {
	staging := changelog.StagingOnly(cl)
	if len(staging.Groups) == 0 || staging.Groups[0].TotalEntries() == 0 {
		return semver.SemVersion{}, false, false
	}

	latest, hasLatest := semver.LatestStable(tags)
	if hasLatest {
		version = semver.Bump(latest.Version, detectBumpLevel(staging.Groups[0], module.Types))
		withVPrefix = latest.HasVPrefix
	} else {
		version, withVPrefix, _ = semver.ParseSemVersion(defaultInitialVersion)
	}

	return version, applyVPrefixPolicy(module.Release.VPrefix, withVPrefix), true
}

// applyVPrefixPolicy applies the release.v-prefix policy: "always" and
// "never" force the prefix, "auto" keeps the value from the tag history or
// the user's input.
func applyVPrefixPolicy(policy string, withVPrefix bool) bool {
	switch policy {
	case "always":
		return true
	case "never":
		return false
	default:
		return withVPrefix
	}
}

// annotateStagingVersion sets NextVersion and NextTag on the staging group of
// out, computed from all staging changes in full (an unfiltered changelog, so
// --audience/--component/--type filters do not change the version).
func annotateStagingVersion(out *changelog.ChangeLog, full *changelog.ChangeLog, module changeentry.ModuleConfig, tags []semver.Tag) {
	version, withVPrefix, ok := nextStagingVersion(module, tags, full)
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
