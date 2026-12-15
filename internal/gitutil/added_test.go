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
	got, ok := FileAddedMeta(h.root, filepath.Join(h.root, path))
	if !ok {
		h.t.Fatalf("%s: no history", path)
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

	// Another name, unchanged text.
	h.move(".changes/archive/1/fix__a.md", ".changes/archive/1/fix__öä.md")
	h.commit()
	h.expect(".changes/archive/1/fix__öä.md", added, "fix__a.md", 1)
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
	if got := FileAddedMetaMany(h.root, []string{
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
	if _, ok := FileAddedMeta(h.root, filepath.Join(h.root, ".changes/fix__a.md")); ok {
		t.Fatal("an untracked file has no history")
	}
}
