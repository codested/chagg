package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests run chagg as a program: this test binary is chagg when the variable
// is set.
const runAsChagg = "CHAGG_TEST_RUN_AS_CHAGG"

func TestMain(m *testing.M) {
	if os.Getenv(runAsChagg) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// repo is a repository in which each commit is made an hour after the last one.
type repo struct {
	t    *testing.T
	dir  string
	hour int
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.name", "t")
	r.git("config", "user.email", "t@example.com")
	r.git("config", "commit.gpgsign", "false")
	r.git("config", "tag.gpgsign", "false")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	r.hour++
	date := time.Date(2026, 1, 1, r.hour, 0, 0, 0, time.UTC).Format(time.RFC3339)
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(path, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// entry commits a change entry, whose text is its name.
func (r *repo) entry(name string) {
	r.t.Helper()
	r.write(".changes/"+name+".md", name+"\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", name)
}

type result struct {
	code           int
	stdout, stderr string
}

// chagg runs it in the repository, without input.
func (r *repo) chagg(args ...string) result {
	r.t.Helper()
	return runChagg(r.t, r.dir, nil, args...)
}

func runChagg(t *testing.T, dir string, stdin io.Reader, args ...string) result {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), runAsChagg+"=1", "CHAGG_USER_CONFIG="+filepath.Join(t.TempDir(), "none.yaml"))
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	timer := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	err := cmd.Run()
	if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok {
		t.Fatal(err)
	}
	return result{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

func (r *repo) expect(got result, code int, contains string) {
	r.t.Helper()
	if got.code != code || !strings.Contains(got.stdout+got.stderr, contains) {
		r.t.Fatalf("want exit %d and %q, got exit %d\nstdout: %s\nstderr: %s", code, contains, got.code, got.stdout, got.stderr)
	}
}

// releases returns the entries of each release in the full changelog, as
// "1.0.0: fix__a, fix__b", newest release first.
func (r *repo) releases() []string {
	r.t.Helper()
	got := r.chagg("generate", "-n", "0", "--format", "json")
	var doc struct {
		Groups []struct {
			Version string
			Types   []struct{ Entries []struct{ Preview string } }
		}
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		r.t.Fatalf("%v\n%s%s", err, got.stdout, got.stderr)
	}
	var releases []string
	for _, g := range doc.Groups {
		var names []string
		for _, typ := range g.Types {
			for _, e := range typ.Entries {
				names = append(names, e.Preview)
			}
		}
		slices.Sort(names)
		releases = append(releases, g.Version+": "+strings.Join(names, ", "))
	}
	return releases
}

func (r *repo) expectReleases(want ...string) {
	r.t.Helper()
	if got := r.releases(); !slices.Equal(got, want) {
		r.t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// ── which release an entry belongs to ────────────────────────────────────────

func TestEntryOfABranchMergedAfterATag(t *testing.T) {
	merges := map[string]func(r *repo){
		"merge": func(r *repo) { r.git("merge", "-q", "--no-ff", "--no-edit", "pr") },
		"squash": func(r *repo) {
			r.git("merge", "-q", "--squash", "pr")
			r.git("commit", "-q", "-m", "squashed")
		},
		"rebase": func(r *repo) {
			r.git("rebase", "-q", "main", "pr") // keeps the author date
			r.git("switch", "-q", "main")
			r.git("merge", "-q", "--ff-only", "pr")
		},
	}
	for name, merge := range merges {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.entry("fix__a")
			r.git("tag", "1.0.0")
			r.git("switch", "-q", "-c", "pr")
			r.entry("fix__late")
			r.git("switch", "-q", "main")
			r.entry("fix__b")
			r.git("tag", "1.0.1")
			merge(r)

			r.expectReleases("staging: fix__late", "1.0.1: fix__b", "1.0.0: fix__a")
			r.expect(r.chagg("check", ".changes/fix__late.md"), 0, "[staging] .changes/fix__late.md")
			r.expect(r.chagg("check"), 0, "[staging] .changes/fix__late.md")
			r.expect(r.chagg("release"), 0, "Created local tag 1.0.2 from 1 staging entry.")
			r.expectReleases("1.0.2: fix__late", "1.0.1: fix__b", "1.0.0: fix__a")
		})
	}
}

// A fix made on main and cherry-picked to a hotfix release belongs to that
// release once its branch is merged back.
func TestCherryPickedHotfix(t *testing.T) {
	for name, hot := range map[string]string{"as it was": "fix__hot", "reworded later": "fix__hot, reworded"} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.entry("fix__a")
			r.git("tag", "1.0.0")
			r.git("branch", "rel")
			r.entry("feat__b")
			r.git("tag", "1.1.0-beta.1")
			r.entry("fix__hot")
			fix := r.git("rev-parse", "HEAD")
			r.git("switch", "-q", "rel")
			r.git("cherry-pick", fix)
			r.git("tag", "1.0.1")
			r.expectReleases("1.0.1: fix__hot", "1.0.0: fix__a")
			r.git("switch", "-q", "main")
			r.git("merge", "-q", "--no-ff", "--no-edit", "rel")
			if hot != "fix__hot" {
				r.write(".changes/fix__hot.md", hot+"\n")
				r.git("commit", "-q", "-a", "-m", "reworded")
			}
			r.expectReleases("1.1.0-beta.1: feat__b", "1.0.1: "+hot, "1.0.0: fix__a")
			r.expect(r.chagg("log", "1.0.1"), 0, hot)
			r.expect(r.chagg("check", ".changes/fix__hot.md"), 0, "[1.0.1]")
			r.expect(r.chagg("release"), 0, "tag 1.1.0 from")
			r.expectReleases("1.1.0: feat__b", "1.1.0-beta.1: feat__b", "1.0.1: "+hot, "1.0.0: fix__a")
		})
	}
}

// A change that was reverted before a release and came back after it is new in
// the next one. One that was released stays where it was.
func TestRevertedAndAddedAgain(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.entry("feat__b")
	r.git("revert", "--no-edit", "HEAD")
	r.git("tag", "1.0.0")
	r.git("revert", "--no-edit", "HEAD")
	r.expectReleases("staging: feat__b", "1.0.0: fix__a")
	r.git("tag", "1.1.0")
	r.expectReleases("1.1.0: feat__b", "1.0.0: fix__a")

	r.git("rm", "-q", ".changes/feat__b.md")
	r.git("commit", "-q", "-m", "out")
	r.git("tag", "1.2.0")
	r.entry("feat__b")
	r.expectReleases("1.1.0: feat__b", "1.0.0: fix__a")
}

// Reverted and added again before the same release.
func TestRevertedAndAddedAgainBeforeTheRelease(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.git("revert", "--no-edit", "HEAD")
	r.entry("fix__a")
	r.git("tag", "1.0.0")
	r.expectReleases("1.0.0: fix__a")
}

// The entry's module was moved away and back: it was there all the time.
func TestModuleMovedAwayAndBack(t *testing.T) {
	r := newRepo(t)
	r.write("api/.changes/fix__a.md", "fix__a\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "a")
	r.git("mv", "api", "server")
	r.git("commit", "-q", "-m", "away")
	r.git("tag", "api-1.0.0")
	r.git("mv", "server", "api")
	r.git("commit", "-q", "-m", "back")
	r.expect(r.chagg("check"), 0, "[api-1.0.0]")
}

// A merge that brings a removed entry back has no commit that adds it.
func TestRemovalUndoneByAMerge(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.git("switch", "-q", "-c", "other")
	r.write("x", "")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "x")
	r.git("switch", "-q", "main")
	r.git("rm", "-q", ".changes/fix__a.md")
	r.git("commit", "-q", "-m", "out")
	r.git("merge", "-q", "--no-commit", "--no-ff", "other")
	r.write(".changes/fix__a.md", "fix__a\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "merge, entry kept")
	r.git("tag", "1.0.0")
	r.expectReleases("1.0.0: fix__a")
}

func TestMovedEntriesKeepTheirRelease(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.git("tag", "1.0.0")
	r.entry("fix__b")
	r.write(".changes/1.0.0/.keep", "")
	r.git("mv", ".changes/fix__a.md", ".changes/1.0.0/fix__a.md")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "filed")
	r.git("tag", "1.0.1")
	r.expectReleases("1.0.1: fix__b", "1.0.0: fix__a")
}

func TestModulesHaveTheirOwnReleases(t *testing.T) {
	r := newRepo(t)
	r.write("api/.changes/fix__api.md", "api\n")
	r.write("web/.changes/fix__web.md", "web\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "both")
	r.git("tag", "api-1.0.0")
	got := r.chagg("check")
	r.expect(got, 0, "[api] [api-1.0.0]")
	r.expect(got, 0, "[web] [staging]")
	r.expect(runChagg(t, filepath.Join(r.dir, "web"), nil, "release"), 0, "Created local tag web-0.1.0")
	r.expect(r.chagg("check"), 0, "[web] [web-0.1.0]")
}

// ── prereleases ──────────────────────────────────────────────────────────────

func TestPromotePrereleases(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.git("tag", "1.0.0")
	r.entry("feat__b")
	r.expect(r.chagg("release", "--pre", "beta"), 0, "tag 1.1.0-beta.1 from 1 staging entry.")
	r.expect(r.chagg("release", "--pre", "beta"), 0, "Nothing to release")
	r.expect(r.chagg("log"), 0, "Next calculated tag: 1.1.0 (changes of prereleases only)")

	// A fix during the beta does not lower the version.
	r.entry("fix__c")
	r.expect(r.chagg("generate", "--format", "json", "--only-staging"), 0, `"next_version": "1.1.0"`)
	r.expect(r.chagg("release", "--pre", "beta"), 0, "tag 1.1.0-beta.2 from 1 staging entry.")
	r.expectReleases("1.1.0-beta.2: fix__c", "1.1.0-beta.1: feat__b", "1.0.0: fix__a")

	// The last beta becomes the release, on the same commit.
	r.expect(r.chagg("release", "--pre", "rc"), 0, "tag 1.1.0-rc.1")
	r.expect(r.chagg("release"), 0, "tag 1.1.0 from 2 entries, 2 of them from prereleases.")
	r.expectReleases("1.1.0: feat__b, fix__c", "1.1.0-beta.2: fix__c", "1.1.0-beta.1: feat__b", "1.0.0: fix__a")
	r.expect(r.chagg("release"), 0, "Nothing to release")
	if notes := r.chagg("generate", "--show-staging=false").stdout; !strings.Contains(notes, "feat__b") || strings.Contains(notes, "beta") {
		t.Fatalf("the notes of 1.1.0 are\n%s", notes)
	}
	r.entry("fix__d")
	r.expect(r.chagg("release", "--version-only"), 0, "1.1.1\n")
}

func TestExplicitPrereleaseVersion(t *testing.T) {
	r := newRepo(t)
	r.entry("feat__a")
	r.expect(r.chagg("release", "1.0.0-beta.1"), 0, "tag 1.0.0-beta.1 from")
	r.expect(r.chagg("release", "1.0.0-beta.1"), 3, "tag already exists: 1.0.0-beta.1")
	r.expect(r.chagg("release", "1.0.0-beta.2", "--pre", "beta"), 2, "leave out --pre")
	if tags := r.git("tag"); tags != "1.0.0-beta.1" {
		t.Fatalf("tags: %s", tags)
	}
	// Without a stable release so far, the prerelease says what comes next.
	if got := r.chagg("release", "--version-only"); got.stdout != "1.0.0\n" {
		t.Fatalf("got %+v", got)
	}
	r.expect(r.chagg("release", "1.1.0"), 0, "tag 1.1.0 from 1 entry, 1 of them from prereleases.")
	r.expectReleases("1.1.0: feat__a", "1.0.0-beta.1: feat__a")
}

func TestVersionOnlyPrintsOnlyTheVersion(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	if got := r.chagg("release", "--version-only"); got.stdout != "0.1.0\n" {
		t.Fatalf("got %+v", got)
	}
	r.git("tag", "0.1.0")
	if got := r.chagg("release", "--version-only"); got.stdout != "" || got.code != 0 {
		t.Fatalf("got %+v", got)
	}
}

// ── input ────────────────────────────────────────────────────────────────────

func TestAddWithoutInput(t *testing.T) {
	r := newRepo(t)
	r.write(".changes/.keep", "")
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for _, args := range [][]string{{"add", "x"}, {"add"}} {
		want := r.chagg(append(args, "--no-prompt")...)
		if got := runChagg(t, r.dir, null, args...); got != want || got.code != 2 {
			t.Errorf("chagg %v: got %+v, want %+v", args, got, want)
		}
	}
}

// ── repositories chagg can't work with ───────────────────────────────────────

func TestShallowClone(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	r.git("tag", "1.0.0")
	r.entry("fix__b")
	clone := &repo{t: t, dir: t.TempDir()}
	clone.git("clone", "-q", "--depth", "1", "file://"+r.dir, ".")
	for _, args := range [][]string{{"log"}, {"generate"}, {"release", "--dry-run"}} {
		got := clone.chagg(args...)
		clone.expect(got, 1, "git fetch --unshallow")
		clone.expect(got, 1, "fetch-depth: 0")
	}
	// The entries can be checked, only their versions are unknown.
	clone.expect(clone.chagg("check"), 0, "[unknown] .changes/fix__a.md")
	clone.git("fetch", "-q", "--unshallow", "--tags")
	clone.expectReleases("staging: fix__b", "1.0.0: fix__a")
}

func TestOutsideARepository(t *testing.T) {
	r := &repo{t: t, dir: t.TempDir()}
	for _, args := range [][]string{
		{"log"}, {"check"}, {"check", "x.md"}, {"generate"}, {"release"}, {"add", "fix__x"}, {"init"},
		{"config"}, {"config", "types"}, {"config", "modules"}, {"config", "defaults.rank"}, {"config", "defaults.rank", "1"},
	} {
		r.expect(r.chagg(args...), 2, "not inside a Git repository")
	}
}

func TestRootOfSeveralModules(t *testing.T) {
	r := newRepo(t)
	r.write("app/shop/.changes/fix__a.md", "a\n")
	r.write("api/.changes/fix__b.md", "b\n")
	for _, config := range []string{"", "modules:\n  - {name: shop, changes-dir: app/shop/.changes}\n  - {changes-dir: api/.changes}\n"} {
		if config != "" {
			r.write(".chagg.yaml", config)
		}
		for _, args := range [][]string{{"log"}, {"release"}, {"add", "fix__x"}, {"config"}} {
			got := r.chagg(args...)
			r.expect(got, 2, "several modules")
			r.expect(got, 2, "\n  shop: app/shop")
			r.expect(got, 2, "\n  api: api")
		}
	}
	r.expect(runChagg(t, filepath.Join(r.dir, "api"), nil, "log"), 0, "fix__b")
}

// In the directory of a module that has no notes yet, chagg says what is missing.
func TestModuleWithoutAChangesFolder(t *testing.T) {
	r := newRepo(t)
	r.write("web/.changes/fix__a.md", "a\n")
	r.write("ios/README.md", "ios\n")
	add := func() result { return runChagg(t, filepath.Join(r.dir, "ios"), nil, "add", "fix__x", "--no-prompt") }
	r.expect(add(), 2, "create a .changes folder in its directory first")
	r.write(".chagg.yaml", "modules:\n  - {name: web, changes-dir: web/.changes}\n  - {name: ios, changes-dir: ios/.changes}\n")
	got := add()
	r.expect(got, 2, "\n  ios: ios (create the folder ios/.changes first)")
	if strings.Contains(got.stderr, "web/.changes") {
		t.Errorf("web has its folder: %s", got.stderr)
	}
	if err := os.Mkdir(filepath.Join(r.dir, "ios", ".changes"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.expect(add(), 0, "")
}

// ── exit codes and output ────────────────────────────────────────────────────

func TestExitCodes(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	for _, args := range [][]string{
		{"--nope"}, {"nope"}, {"help", "nope"}, {"log", "--nope"}, {"generate", "-n", "x"}, {"release", "--pre"},
		{"config", "modules", "--nope"}, {"check", "--format", "xml"}, {"config", "modules", "--format", "xml"},
	} {
		if got := r.chagg(args...); got.code != 2 || got.stderr == "" {
			t.Errorf("chagg %v: %+v", args, got)
		}
	}
	r.expect(r.chagg(), 0, "COMMANDS")
	r.expect(r.chagg("help", "log"), 0, "--audience")

	r.git("remote", "add", "origin", filepath.Join(t.TempDir(), "gone"))
	got := r.chagg("release", "--push")
	r.expect(got, 1, "0.1.0 was created but not pushed")
	r.expect(got, 1, "git tag -d 0.1.0")
	// Tried again, also without new entries, it is not taken for done.
	r.expect(r.chagg("release", "--push", "0.1.0"), 3, "tag already exists: 0.1.0")
	r.expect(r.chagg("release", "0.1.0", "--version-only"), 0, "Nothing to release")
	r.expect(r.chagg("release"), 0, "Nothing to release")
	r.entry("fix__b")
	r.expect(r.chagg("release", "0.1.0"), 3, "tag already exists: 0.1.0")
	r.write("new.txt", "")
	r.expect(r.chagg("release"), 3, "uncommitted changes")
}

func TestLogNextTag(t *testing.T) {
	r := newRepo(t)
	r.entry("fix__a")
	nextTag := func() any {
		var doc map[string]any
		if err := json.Unmarshal([]byte(r.chagg("log", "--format", "json").stdout), &doc); err != nil {
			t.Fatal(err)
		}
		next, ok := doc["next_tag"]
		if !ok {
			t.Fatal("no next_tag")
		}
		return next
	}
	if got := nextTag(); got != "0.1.0" {
		t.Errorf("with staging changes: %v", got)
	}
	r.git("tag", "0.1.0")
	if got := nextTag(); got != nil {
		t.Errorf("without staging changes: %v", got)
	}
}

func TestCheckWarnsAboutUnknownKeys(t *testing.T) {
	r := newRepo(t)
	r.write(".changes/fix__a.md", "---\naudience: public\nbmup: major\n---\n\nA\n")
	r.write(".chagg.yaml", "release:\n  v-prefix: never\n  alias-tag: never\ncolour: red\n")
	got := r.chagg("check")
	r.expect(got, 0, `warning: line 3: unknown key "bmup" is ignored; did you mean "bump"?`)
	r.expect(got, 0, `warn  .chagg.yaml, line 3: unknown key "alias-tag" is ignored; did you mean "alias-tags"?`)
	r.expect(got, 0, `unknown key "colour" is ignored; known keys here: defaults, git, types, modules, release`)
	r.expect(r.chagg("check", ".changes/fix__a.md"), 0, `did you mean "bump"?`)

	var doc struct {
		Entries        []struct{ Warnings []string }
		ConfigWarnings []string `json:"config_warnings"`
	}
	if err := json.Unmarshal([]byte(r.chagg("check", "--format", "json").stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Entries) != 1 || len(doc.Entries[0].Warnings) != 1 || len(doc.ConfigWarnings) != 2 {
		t.Fatalf("got %+v", doc)
	}

	r.write(".changes/fix__a.md", "---\nbump: major\ncomponent: [a]\naudience: b\nrank: 1\nissue: 2\nrelease: 1.0.0\n---\n\nA\n")
	r.write(".chagg.yaml", fmt.Sprintf("defaults: {audience: a, rank: 1, component: [b]}\n"+
		"git: {write: {allow: true, operations: {add-change: true, create-release-tag: true, push-release-tag: false}}}\n"+
		"types: [{id: perf, aliases: [p], title: Speed, default-bump: patch, order: 9}]\nrelease: {v-prefix: auto, alias-tags: auto}\n"+
		"modules: [{name: %q, changes-dir: .changes, tag-prefix: v, defaults: {rank: 2}, types: [], release: {}}]\n", "app"))
	if got := r.chagg("check"); got.code != 0 || strings.Contains(got.stdout, "warn") {
		t.Fatalf("known keys: %+v", got)
	}
}

// The release flow of the README works as written.
func TestReadmeReleaseFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, flow, _ := strings.Cut(string(readme), "## Typical release flow\n\n```bash\n")
	flow, _, ok := strings.Cut(flow, "```")
	if !ok {
		t.Fatal("no release flow in the README")
	}

	r := newRepo(t)
	r.write("main.go", "package main\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "first")
	remote := t.TempDir()
	r.git("init", "-q", "--bare", remote)
	r.git("remote", "add", "origin", remote)
	r.git("push", "-q", "-u", "origin", "main")
	r.expect(r.chagg("init", "--no-prompt"), 0, "Created")

	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, "chagg")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-ec", flow)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), runAsChagg+"=1", "PATH="+bin+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	changelog, _ := os.ReadFile(filepath.Join(r.dir, "CHANGELOG.md"))
	if !strings.Contains(string(changelog), "## 0.1.0") || !strings.Contains(string(changelog), "OAuth") {
		t.Fatalf("CHANGELOG.md:\n%s", changelog)
	}
	if tags := r.git("ls-remote", "--tags", "origin"); !strings.HasSuffix(tags, "refs/tags/0.1.0") {
		t.Fatalf("pushed tags: %s", tags)
	}
}
