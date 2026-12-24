package gitutil

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/codested/chagg/internal/semver"
)

// TagHistory is the commit graph behind a repository's release tags. It
// answers which release was the first to contain a commit.
type TagHistory struct {
	index   map[string]int32 // by commit hash; ancestors have higher numbers
	parents [][]int32
}

// LoadTagHistory reads the history of all tags in one git call. Tags of several
// modules can share it.
func LoadTagHistory(repoRoot string, tags []semver.Tag) (*TagHistory, error) {
	h := &TagHistory{index: make(map[string]int32)}
	var commits []string
	for _, tag := range tags {
		if tag.Commit != "" {
			commits = append(commits, tag.Commit)
		}
	}
	if len(commits) == 0 {
		return h, nil
	}
	slices.Sort(commits)

	raw, err := runGitInput(repoRoot, strings.Join(slices.Compact(commits), "\n")+"\n",
		"rev-list", "--topo-order", "--parents", "--stdin")
	if err != nil {
		return nil, fmt.Errorf("read the history of the release tags: %w", err)
	}
	lines := SplitLines(raw)
	h.parents = make([][]int32, len(lines))
	for i, line := range lines {
		hash, _, _ := strings.Cut(line, " ")
		h.index[hash] = int32(i)
	}
	for i, line := range lines {
		_, rest, _ := strings.Cut(line, " ")
		for _, parent := range strings.Fields(rest) {
			if p, ok := h.index[parent]; ok {
				h.parents[i] = append(h.parents[i], p)
			}
		}
	}
	return h, nil
}

// FirstTags returns a function that names the first of tags that has a file:
// its history contains a commit that added the file, and none that removed it
// after that. A tag comes before all tags made on top of it, whatever their
// dates and versions; between tags on separate branches, and tags on one
// commit, the first one in tags wins.
func (h *TagHistory) FirstTags(tags []semver.Tag) func(file FileHistory) (semver.Tag, bool) {
	const none = int32(-1)
	first := make([]int32, len(h.parents)) // index into tags, by commit
	for i := range first {
		first[i] = none
	}
	tagAt := make(map[int32]int32) // the first tag of a commit
	for i, tag := range tags {
		if c, ok := h.index[tag.Commit]; ok {
			if _, taken := tagAt[c]; !taken {
				tagAt[c] = int32(i)
			}
		}
	}

	// unassigned returns c and its ancestors that belong to no tag so far. All
	// ancestors of an assigned commit are assigned too.
	seen := make([]int32, len(h.parents))
	round := int32(0)
	unassigned := func(c int32) []int32 {
		if first[c] != none {
			return nil
		}
		round++
		seen[c] = round
		found := []int32{c}
		for i := 0; i < len(found); i++ {
			for _, p := range h.parents[found[i]] {
				if first[p] == none && seen[p] != round {
					seen[p] = round
					found = append(found, p)
				}
			}
		}
		return found
	}

	order := make([]int32, len(tags)) // by index into tags: which one was first
	next := int32(0)
	for _, tag := range tags {
		c, ok := h.index[tag.Commit]
		if !ok {
			continue
		}
		commits := unassigned(c)
		// Usually older versions are done by now. One that is not, such as
		// 2.0.0 below a later 1.9.0, goes first; ancestors before descendants.
		var tagged []int32
		for _, commit := range commits {
			if _, ok := tagAt[commit]; ok {
				tagged = append(tagged, commit)
			}
		}
		slices.SortFunc(tagged, func(a, b int32) int { return cmp.Compare(b, a) })
		for _, commit := range tagged {
			rest := commits
			if len(tagged) > 1 {
				rest = unassigned(commit)
			}
			for _, r := range rest {
				first[r] = tagAt[commit]
			}
			order[tagAt[commit]] = next
			next++
		}
	}

	return func(file FileHistory) (semver.Tag, bool) {
		best, bestOfAll := none, none
		kept := false // some commit added the file for good, maybe in no tag so far
		earlier := func(t, than int32) bool { return than == none || order[t] < order[than] }
		for _, hash := range file.Added {
			added, ok := h.index[hash]
			if !ok || first[added] == none {
				kept = true
				continue
			}
			t := first[added]
			if earlier(t, bestOfAll) {
				bestOfAll = t
			}
			if slices.ContainsFunc(file.Removed, func(hash string) bool {
				removed, ok := h.index[hash]
				return ok && first[removed] == t && h.isAncestor(added, removed)
			}) {
				continue
			}
			kept = true
			if earlier(t, best) {
				best = t
			}
		}
		if !kept {
			// A merge brought the file back, without a commit that adds it.
			best = bestOfAll
		}
		if best == none {
			return semver.Tag{}, false
		}
		return tags[best], true
	}
}

// isAncestor reports whether the history of commit c contains commit a.
func (h *TagHistory) isAncestor(a, c int32) bool {
	seen := map[int32]bool{c: true}
	queue := []int32{c}
	for i := 0; i < len(queue); i++ {
		if queue[i] == a {
			return true
		}
		for _, p := range h.parents[queue[i]] {
			if p <= a && !seen[p] {
				seen[p] = true
				queue = append(queue, p)
			}
		}
	}
	return false
}

// IsShallow reports whether the repository was cloned without its full history.
func IsShallow(repoRoot string) bool {
	out, err := RunGit(repoRoot, "rev-parse", "--is-shallow-repository")
	return err == nil && strings.TrimSpace(out) == "true"
}
