package commands

import (
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
)

// resolveReleaseRule resolves how `chagg release` would name a tag at HEAD, with
// the functions that command uses. It is nil in a repository without commits.
func resolveReleaseRule(repoRoot string, module changeentry.ModuleConfig) (*changelog.ReleaseRule, error) {
	commit, err := gitutil.RunGit(repoRoot, "rev-parse", "--quiet", "--verify", "HEAD")
	if err != nil {
		return nil, nil
	}
	tags, err := gitutil.ListSemVerTags(repoRoot, module.TagPrefix)
	if err != nil {
		return nil, err
	}
	aliasTags, err := resolveAliasTags(repoRoot, module)
	if err != nil {
		return nil, err
	}
	config, err := releaseRuleConfig(repoRoot)
	if err != nil {
		return nil, err
	}

	rule := &changelog.ReleaseRule{
		Commit:    strings.TrimSpace(commit),
		TagPrefix: module.TagPrefix,
		VPrefix:   releaseVPrefix(module, tags, false),
		CreateTag: module.GitWrite.AllowsReleaseTag(),
		AliasTags: aliasTags,
		Config:    config,
	}
	if latest, ok := semver.LatestStable(tags); ok {
		rule.LatestStableTag = &latest.Name
	}
	return rule, nil
}

func releaseRuleConfig(repoRoot string) (changelog.ReleaseRuleConfig, error) {
	name, ok, err := changeentry.RepoConfigName(repoRoot)
	if err != nil || !ok {
		return changelog.ReleaseRuleConfig{Path: changeentry.ConfigFileNames[0]}, err
	}
	// Of the file that was read: edited after the checkout, it must not pass for
	// the one of the commit.
	blob, err := gitutil.RunGit(repoRoot, "hash-object", "--", name)
	if err != nil {
		return changelog.ReleaseRuleConfig{}, err
	}
	blob = strings.TrimSpace(blob)
	return changelog.ReleaseRuleConfig{Path: name, Blob: &blob}, nil
}
