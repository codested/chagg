package gitutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// history is a repository whose commits are one day apart.
type history struct {
	t    *testing.T
	root string
	day  int
}

func newHistory(t *testing.T) *history {
	t.Helper()
	h := &history{t: t, root: t.TempDir()}
	h.git("init", "-q", "-b", "main")
	return h
}

func (h *history) git(args ...string) string {
	h.t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
	}, args...)...)
	cmd.Dir = h.root
	date := fmt.Sprintf("2026-01-%02dT12:00:00Z", h.day)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		h.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (h *history) write(path, text string) {
	h.t.Helper()
	full := filepath.Join(h.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *history) move(from, to string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(h.root, to)), 0o755); err != nil {
		h.t.Fatal(err)
	}
	h.git("mv", from, to)
}

// commit commits everything on the next day and returns the hash.
func (h *history) commit() string {
	h.t.Helper()
	h.day++
	h.git("add", "-A")
	h.git("commit", "-q", "--allow-empty", "-m", "c")
	return h.git("rev-parse", "HEAD")
}

// expect checks that path was first added as name, by the commit hash on day.
func (h *history) expect(path, hash, name string, day int) {
	h.t.Helper()
	got, ok, err := FileAddedMeta(h.root, filepath.Join(h.root, path))
	if !ok {
		h.t.Fatalf("%s: no history (error: %v)", path, err)
	}
	if got.AddedCommitHash != hash || got.OriginalFilename != name || got.AddedAt.Day() != day {
		h.t.Fatalf("%s: added as %s on day %d in %s, want %s on day %d in %s", path,
			got.OriginalFilename, got.AddedAt.Day(), got.AddedCommitHash, name, day, hash)
	}
}

const longEntry = "---\ncomponent: [api]\n---\n\nThe export has a date\n\nEach row starts with the day it is from.\n"

func TestFileAddedMeta_FollowsMoves(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	added := h.commit()
	h.move(".changes/fix__a.md", ".changes/1.0.0/fix__a.md")
	h.commit()
	h.expect(".changes/1.0.0/fix__a.md", added, "fix__a.md", 1)

	// Again, edited on the way.
	h.move(".changes/1.0.0/fix__a.md", ".changes/archive/1/fix__a.md")
	h.write(".changes/archive/1/fix__a.md", strings.Replace(longEntry, "---\n", "---\nrelease: 1.0.0\n", 1))
	h.commit()
	h.expect(".changes/archive/1/fix__a.md", added, "fix__a.md", 1)

	// Another name is another entry, also with the same text.
	h.move(".changes/archive/1/fix__a.md", ".changes/archive/1/fix__öä.md")
	renamed := h.commit()
	h.expect(".changes/archive/1/fix__öä.md", renamed, "fix__öä.md", 4)
}

func TestFileAddedMeta_NameUsedAgainAfterAMove(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	first := h.commit()
	h.move(".changes/fix__a.md", ".changes/1.0.0/fix__a.md")
	h.commit()
	h.write(".changes/fix__a.md", "Something else entirely\n")
	second := h.commit()

	h.expect(".changes/1.0.0/fix__a.md", first, "fix__a.md", 1)
	h.expect(".changes/fix__a.md", second, "fix__a.md", 3)
	if got, _ := FileAddedMetaMany(h.root, []string{
		filepath.Join(h.root, ".changes/fix__a.md"), filepath.Join(h.root, ".changes/1.0.0/fix__a.md"),
	}); got[filepath.Join(h.root, ".changes/fix__a.md")].AddedCommitHash != second ||
		got[filepath.Join(h.root, ".changes/1.0.0/fix__a.md")].AddedCommitHash != first {
		t.Fatalf("both at once: %+v", got)
	}
}

func TestFileAddedMeta_SimilarNewEntryIsNew(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	h.commit()
	h.git("rm", "-q", ".changes/fix__a.md")
	h.write(".changes/fix__b.md", strings.Replace(longEntry, "a date", "a time", 1))
	added := h.commit()
	h.expect(".changes/fix__b.md", added, "fix__b.md", 2)
}

func TestFileAddedMeta_OtherModules(t *testing.T) {
	h := newHistory(t)
	h.write("a/.changes/fix__a.md", longEntry)
	h.write("a/.changes/fix__stays.md", "Stays here\n")
	first := h.commit()
	h.move("a/.changes/fix__a.md", "b/.changes/fix__a.md")
	moved := h.commit()
	// Filed in the wrong module first: new in the right one.
	h.expect("b/.changes/fix__a.md", moved, "fix__a.md", 2)

	// The whole module moved: its entries are the same ones.
	h.move("a", "apps/a")
	h.commit()
	h.expect("apps/a/.changes/fix__stays.md", first, "fix__stays.md", 1)
}

func TestFileAddedMeta_MovedOnMainWhileABranchWasOpen(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	first := h.commit()
	h.git("switch", "-q", "-c", "feature")
	h.write(".changes/fix__b.md", "From the branch, with a text of its own\n")
	onBranch := h.commit()
	h.git("switch", "-q", "main")
	h.move(".changes/fix__a.md", ".changes/1.0.0/fix__a.md")
	h.commit()
	h.day++
	h.git("merge", "-q", "--no-edit", "feature")

	h.expect(".changes/1.0.0/fix__a.md", first, "fix__a.md", 1)
	h.expect(".changes/fix__b.md", onBranch, "fix__b.md", 2)
}

func TestFileAddedMeta_Untracked(t *testing.T) {
	h := newHistory(t)
	h.commit()
	h.write(".changes/fix__a.md", longEntry)
	if _, ok, err := FileAddedMeta(h.root, filepath.Join(h.root, ".changes/fix__a.md")); ok || err != nil {
		t.Fatalf("an untracked file has no history: %v, %v", ok, err)
	}
}

func TestFileAddedMeta_NoCommitsYet(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	if _, ok, err := FileAddedMeta(h.root, filepath.Join(h.root, ".changes/fix__a.md")); ok || err != nil {
		t.Fatalf("a repository without commits has no history: %v, %v", ok, err)
	}
}

func TestFileAddedMeta_BrokenHistoryIsAnError(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	h.commit()
	h.write("other.txt", "x")
	h.commit()
	parent := h.git("rev-parse", "HEAD^")
	if err := os.Remove(filepath.Join(h.root, ".git/objects", parent[:2], parent[2:])); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FileAddedMeta(h.root, filepath.Join(h.root, ".changes/fix__a.md")); err == nil {
		t.Fatal("want an error: the entry would count as unreleased")
	}
}

// The same entry on a release branch and, later, cherry-picked to main counts
// from the release branch on.
func TestFileAddedMeta_CherryPickedHotfix(t *testing.T) {
	h := newHistory(t)
	h.commit()
	h.git("switch", "-q", "-c", "release")
	h.write(".changes/fix__a.md", longEntry)
	released := h.commit()
	h.write(".changes/fix__b.md", "Only on the branch\n")
	h.commit()
	h.git("switch", "-q", "main")
	h.day++
	h.git("cherry-pick", released)
	// The author date stays, the commit is another one.
	h.git("commit", "-q", "--amend", "--no-edit", "--reset-author")
	h.day++
	h.git("merge", "-q", "--no-edit", "release")
	h.expect(".changes/fix__a.md", released, "fix__a.md", 2)
}

// Monthly entries with the same text are different entries.
func TestFileAddedMeta_SameTextOtherNameIsNew(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/chore__deps-jan.md", longEntry)
	h.commit()
	h.git("rm", "-q", ".changes/chore__deps-jan.md")
	h.write(".changes/chore__deps-feb.md", longEntry)
	added := h.commit()
	h.expect(".changes/chore__deps-feb.md", added, "chore__deps-feb.md", 2)
}

func TestFileAddedMeta_UnusualNames(t *testing.T) {
	names := []string{`fix__"quoted".md`, `fix__back\slash.md`, "fix__tab\there.md", "fix__new\nline.md", "fix__a\u0308.md", "fix__\u00e4\u00f6.md"}
	h := newHistory(t)
	for _, name := range names {
		h.write(".changes/"+name, "Entry "+name+"\n")
	}
	added := h.commit()
	h.day = 1
	h.commit()
	for _, name := range names {
		got, ok, err := FileAddedMeta(h.root, filepath.Join(h.root, ".changes", name))
		if !ok || got.AddedCommitHash != added {
			t.Errorf("%q: %+v, %v, %v", name, got, ok, err)
		}
	}
}

func TestFileAddedMeta_MovedAndNameUsedAgainInOneCommit(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__a.md", longEntry)
	first := h.commit()
	h.move(".changes/fix__a.md", ".changes/1.0.0/fix__a.md")
	h.write(".changes/fix__a.md", "Something else entirely\n")
	second := h.commit()
	h.expect(".changes/1.0.0/fix__a.md", first, "fix__a.md", 1)
	h.expect(".changes/fix__a.md", second, "fix__a.md", 2)
}

func TestFileAddedMeta_SameEntryInSeveralModules(t *testing.T) {
	h := newHistory(t)
	for _, m := range []string{"a", "b", "c", "d"} {
		h.write(m+"/.changes/fix__x.md", longEntry)
	}
	first := h.commit()
	h.git("rm", "-q", "a/.changes/fix__x.md", "d/.changes/fix__x.md")
	h.move("b/.changes/fix__x.md", "b/.changes/1.0.0/fix__x.md")
	h.move("c/.changes/fix__x.md", "c/.changes/1.0.0/fix__x.md")
	h.commit()
	h.expect("b/.changes/1.0.0/fix__x.md", first, "fix__x.md", 1)
	h.expect("c/.changes/1.0.0/fix__x.md", first, "fix__x.md", 1)
}

// One commit replaces an entry by another one of the same name.
func TestFileAddedMeta_OtherTextSameNameIsNew(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/1.0/chore__deps.md", longEntry)
	h.commit()
	h.git("rm", "-q", ".changes/1.0/chore__deps.md")
	h.write(".changes/1.1/chore__deps.md", "---\ncomponent: [api]\n---\n\nNew payment software\n\nCards work again.\n")
	added := h.commit()
	h.expect(".changes/1.1/chore__deps.md", added, "chore__deps.md", 2)
}

func TestFileAddedMeta_TwoEditedMovesOfOneName(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/1.0/fix__x.md", "The first title\n\nThe first text.\n")
	first := h.commit()
	h.write(".changes/next/fix__x.md", "Another title\n\nAnother text.\n")
	second := h.commit()
	h.move(".changes/1.0/fix__x.md", ".changes/released/1.0/fix__x.md")
	h.write(".changes/released/1.0/fix__x.md", "The first title\n\nThe first text, corrected.\n")
	h.move(".changes/next/fix__x.md", ".changes/1.1/fix__x.md")
	h.write(".changes/1.1/fix__x.md", "Another title\n\nAnother text, corrected.\n")
	h.commit()
	h.expect(".changes/released/1.0/fix__x.md", first, "fix__x.md", 1)
	h.expect(".changes/1.1/fix__x.md", second, "fix__x.md", 2)
}

func TestFileAddedMeta_ModulesRenamedTogether(t *testing.T) {
	h := newHistory(t)
	h.write("foo-api/.changes/feature__init.md", "The API\n\nIt answers.\n")
	api := h.commit()
	h.write("foo-web/.changes/feature__init.md", "The web app\n\nIt shows.\n")
	web := h.commit()
	h.git("mv", "foo-api", "api")
	h.git("mv", "foo-web", "web")
	h.commit()
	h.expect("api/.changes/feature__init.md", api, "feature__init.md", 1)
	h.expect("web/.changes/feature__init.md", web, "feature__init.md", 2)
}

func TestFileAddedMeta_ModulesWithTheSameFirstEntryMovedTogether(t *testing.T) {
	h := newHistory(t)
	h.write("a/.changes/feature__initial-release.md", "First release\n")
	a := h.commit()
	h.write("b/.changes/feature__initial-release.md", "First release\n")
	b := h.commit()
	h.move("a", "packages/a")
	h.move("b", "packages/b")
	h.commit()
	h.expect("packages/a/.changes/feature__initial-release.md", a, "feature__initial-release.md", 1)
	h.expect("packages/b/.changes/feature__initial-release.md", b, "feature__initial-release.md", 2)
}

func TestFileAddedMeta_OtherModuleInPlaceOfADeletedOne(t *testing.T) {
	h := newHistory(t)
	h.write("legacy/.changes/feature__init.md", "The old app\n\nIt works.\n")
	h.commit()
	h.git("rm", "-rq", "legacy")
	h.write("shop/.changes/feature__init.md", "The shop\n\nIt sells.\n")
	added := h.commit()
	h.expect("shop/.changes/feature__init.md", added, "feature__init.md", 2)
}

func TestFileAddedMeta_OnlyEntryFiledInAnotherModule(t *testing.T) {
	h := newHistory(t)
	h.write("a/main.go", "package a\n")
	h.write("a/.changes/fix__x.md", longEntry)
	h.commit()
	h.move("a/.changes/fix__x.md", "b/.changes/fix__x.md")
	moved := h.commit()
	h.expect("b/.changes/fix__x.md", moved, "fix__x.md", 2)
}

func TestFileAddedMeta_RootChangesMovedToAModule(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__x.md", longEntry)
	h.write(".changes/fix__y.md", "Title\n\nText.\n")
	first := h.commit()
	h.move(".changes", "app/.changes")
	h.write("app/.changes/fix__y.md", "Title\n\nText, corrected.\n")
	h.commit()
	h.expect("app/.changes/fix__x.md", first, "fix__x.md", 1)
	h.expect("app/.changes/fix__y.md", first, "fix__y.md", 1)
}

func TestFileAddedMeta_LiteralPathspecsFromAHook(t *testing.T) {
	h := newHistory(t)
	h.write(".changes/fix__x.md", longEntry)
	added := h.commit()
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	h.expect(".changes/fix__x.md", added, "fix__x.md", 1)
}

func TestFileAddedMeta_OldModulePathUsedAgain(t *testing.T) {
	h := newHistory(t)
	h.write("a/.changes/fix__x.md", longEntry)
	first := h.commit()
	h.write("a/.changes/1.0.0/fix__y.md", "Filed\n")
	h.write("b/.changes/fix__y.md", "Filed\n")
	filed := h.commit()
	h.git("mv", "a", "apps-a")
	h.commit()
	h.move("apps-a", "apps/a") // and again
	h.move("b", "apps/b")
	h.commit()
	h.write("a/.changes/fix__x.md", "A new module where the old one was\n")
	h.commit()

	h.expect("apps/a/.changes/fix__x.md", first, "fix__x.md", 1)
	h.expect("apps/a/.changes/1.0.0/fix__y.md", filed, "fix__y.md", 2)
	h.expect("apps/b/.changes/fix__y.md", filed, "fix__y.md", 2)
}
