package gitutil

import (
	"testing"

	"github.com/codested/chagg/internal/semver"
)

// firstTags returns the name of the first release with each commit.
func (h *history) firstTags(prefix string) func(commit string) string {
	h.t.Helper()
	tags, err := ListSemVerTags(h.root, prefix)
	if err != nil {
		h.t.Fatal(err)
	}
	th, err := LoadTagHistory(h.root, tags)
	if err != nil {
		h.t.Fatal(err)
	}
	first := th.FirstTags(tags)
	return func(commit string) string {
		tag, _ := first(FileHistory{Added: []string{commit}})
		return tag.Name
	}
}

func (h *history) expectTags(prefix string, want map[string]string) {
	h.t.Helper()
	first := h.firstTags(prefix)
	for commit, tag := range want {
		if got := first(commit); got != tag {
			h.t.Errorf("%s: first in %q, want %q", h.git("log", "-1", "--format=%s", commit), got, tag)
		}
	}
}

// named commits everything with a message and returns the hash.
func (h *history) named(message string) string {
	h.t.Helper()
	h.day++
	h.git("add", "-A")
	h.git("commit", "-q", "--allow-empty", "-m", message)
	return h.git("rev-parse", "HEAD")
}

func TestFirstTags_BranchMergedAfterATag(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	h.git("tag", "1.0.0")
	h.git("switch", "-q", "-c", "pr")
	onBranch := h.named("on the branch")
	h.git("switch", "-q", "main")
	b := h.named("b")
	h.git("tag", "1.0.1")
	h.day++
	h.git("merge", "-q", "--no-ff", "--no-edit", "pr")
	h.expectTags("", map[string]string{a: "1.0.0", b: "1.0.1", onBranch: ""})
	h.git("tag", "1.0.2")
	h.expectTags("", map[string]string{a: "1.0.0", b: "1.0.1", onBranch: "1.0.2"})
}

func TestFirstTags_MaintenanceBranch(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	h.git("tag", "1.0.0")
	b := h.named("b")
	h.git("tag", "2.0.0")
	h.git("switch", "-q", "-c", "1.x", "1.0.0")
	hotfix := h.named("hotfix")
	h.git("tag", "1.0.1") // later than 2.0.0
	h.git("switch", "-q", "main")
	h.day++
	h.git("merge", "-q", "--no-ff", "--no-edit", "1.x")
	c := h.named("c")
	h.git("tag", "2.1.0")
	h.expectTags("", map[string]string{a: "1.0.0", b: "2.0.0", hotfix: "1.0.1", c: "2.1.0"})
}

func TestFirstTags_LateAnnotatedTagOnAnOlderCommit(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	b := h.named("b")
	c := h.named("c")
	h.git("tag", "1.1.0", c)
	h.day += 5
	h.git("tag", "-a", "-m", "late", "1.0.0", a)
	h.expectTags("", map[string]string{a: "1.0.0", b: "1.1.0", c: "1.1.0"})
}

// A lower version made later on top of a higher one: the higher one was first.
func TestFirstTags_LowerVersionLater(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	h.git("tag", "2026.1.0")
	b := h.named("b")
	h.git("tag", "2026.2.0")
	c := h.named("c")
	h.git("tag", "1.0.0")
	h.expectTags("", map[string]string{a: "2026.1.0", b: "2026.2.0", c: "1.0.0"})
}

func TestFirstTags_ModulesAndPrereleases(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	h.git("tag", "api-1.0.0")
	b := h.named("b")
	h.git("tag", "web-1.0.0-beta.1")
	h.git("tag", "web-1.0.0")
	c := h.named("c")
	h.git("tag", "api-1.1.0")
	h.expectTags("api-", map[string]string{a: "api-1.0.0", b: "api-1.1.0", c: "api-1.1.0"})
	h.expectTags("web-", map[string]string{a: "web-1.0.0-beta.1", b: "web-1.0.0-beta.1", c: ""})
}

func TestFirstTags_TagOnSomethingElse(t *testing.T) {
	h := newHistory(t)
	h.write("a.txt", "a")
	a := h.named("a")
	h.git("tag", "-a", "-m", "a file", "0.9.0", "HEAD:a.txt")
	h.git("tag", "1.0.0")
	h.expectTags("", map[string]string{a: "1.0.0"})
}

func TestTagHistory_WithoutTags(t *testing.T) {
	h := newHistory(t)
	a := h.named("a")
	h.expectTags("", map[string]string{a: "", "": ""})
	if _, ok := (&TagHistory{}).FirstTags([]semver.Tag{{Name: "1.0.0"}})(FileHistory{Added: []string{""}}); ok {
		t.Error("an uncommitted file is in no release")
	}
}

// A branch with the name of a tag does not change the tag's name.
func TestListSemVerTags_BranchOfTheSameName(t *testing.T) {
	h := newHistory(t)
	h.named("a")
	h.git("tag", "1.0.0")
	h.git("branch", "1.0.0")
	tags, err := ListSemVerTags(h.root, "")
	if err != nil || len(tags) != 1 || tags[0].Name != "1.0.0" {
		t.Fatalf("got %+v, %v", tags, err)
	}
}

func TestIsShallow(t *testing.T) {
	h := newHistory(t)
	h.named("a")
	h.named("b")
	clone := t.TempDir()
	if _, err := RunGit(clone, "clone", "-q", "--depth", "1", "file://"+h.root, "."); err != nil {
		t.Fatal(err)
	}
	if IsShallow(h.root) || !IsShallow(clone) {
		t.Fatalf("full: %v, shallow: %v", IsShallow(h.root), IsShallow(clone))
	}
}
