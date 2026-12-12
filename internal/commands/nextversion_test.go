package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/gitutil"
	"github.com/codested/chagg/internal/semver"
	"github.com/urfave/cli/v3"
)

func stagingLog(entries ...changeentry.Entry) *changelog.ChangeLog {
	metas := make([]changelog.EntryWithMeta, len(entries))
	for i, e := range entries {
		metas[i] = changelog.EntryWithMeta{Entry: e}
	}
	return &changelog.ChangeLog{Groups: []changelog.VersionGroup{{
		Version:    "staging",
		TypeGroups: []changelog.TypeGroup{{Entries: metas}},
	}}}
}

func vTag(name string) semver.Tag {
	v, hasV, err := semver.ParseSemVersion(name)
	if err != nil {
		panic(err)
	}
	return semver.Tag{Name: name, Version: v, HasVPrefix: hasV}
}

func TestNextStagingVersionNoStaging(t *testing.T) {
	_, _, ok := nextStagingVersion(changeentry.ModuleConfig{}, []semver.Tag{vTag("v1.0.0")}, &changelog.ChangeLog{})
	if ok {
		t.Fatal("expected no next version without staging changes")
	}
}

func TestNextStagingVersionRespectsPerEntryBump(t *testing.T) {
	module := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry()}
	cl := stagingLog(changeentry.Entry{Type: changeentry.ChangeTypeFix, Bump: changeentry.BumpLevelMajor})

	v, withV, ok := nextStagingVersion(module, []semver.Tag{vTag("v1.2.3")}, cl)
	if !ok || v.String(withV) != "v2.0.0" {
		t.Fatalf("expected v2.0.0, got %s (ok=%v)", v.String(withV), ok)
	}
}

func TestNextStagingVersionFeatureBumpsMinorWithoutVPrefix(t *testing.T) {
	module := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry()}
	cl := stagingLog(changeentry.Entry{Type: changeentry.ChangeTypeFeature})

	v, withV, ok := nextStagingVersion(module, []semver.Tag{vTag("0.14.7")}, cl)
	if !ok || v.String(withV) != "0.15.0" {
		t.Fatalf("expected 0.15.0, got %s", v.String(withV))
	}
}

func TestNextStagingVersionWithoutTagsStartsAt010(t *testing.T) {
	module := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry()}
	cl := stagingLog(changeentry.Entry{Type: changeentry.ChangeTypeFeature})

	v, withV, ok := nextStagingVersion(module, nil, cl)
	if !ok || v.String(withV) != "0.1.0" {
		t.Fatalf("expected 0.1.0, got %s", v.String(withV))
	}
}

func TestNextStagingVersionAppliesVPrefixPolicy(t *testing.T) {
	cl := stagingLog(changeentry.Entry{Type: changeentry.ChangeTypeFix})

	always := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry(), Release: changeentry.ReleasePolicy{VPrefix: "always"}}
	if v, withV, _ := nextStagingVersion(always, []semver.Tag{vTag("1.0.0")}, cl); v.String(withV) != "v1.0.1" {
		t.Fatalf("always: expected v1.0.1, got %s", v.String(withV))
	}

	never := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry(), Release: changeentry.ReleasePolicy{VPrefix: "never"}}
	if v, withV, _ := nextStagingVersion(never, []semver.Tag{vTag("v1.0.0")}, cl); v.String(withV) != "1.0.1" {
		t.Fatalf("never: expected 1.0.1, got %s", v.String(withV))
	}
}

func TestExplicitVersionVPrefixFollowsLatestTag(t *testing.T) {
	cases := []struct {
		name      string
		typedV    bool
		latest    semver.Tag
		hasLatest bool
		want      bool
	}{
		{"bare version, v-tagged repo", false, vTag("v1.3.0"), true, true},
		{"bare version, plain repo", false, vTag("1.3.0"), true, false},
		{"v version, plain repo keeps v", true, vTag("1.3.0"), true, true},
		{"bare version, no tags", false, semver.Tag{}, false, false},
	}
	for _, c := range cases {
		if got := explicitVersionVPrefix(c.typedV, c.latest, c.hasLatest); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAnnotateStagingVersionUsesFullChangelog(t *testing.T) {
	module := changeentry.ModuleConfig{Types: changeentry.DefaultTypeRegistry(), TagPrefix: "api-"}
	// The filtered output only has a fix; the full staging also has a feature.
	out := stagingLog(changeentry.Entry{Type: changeentry.ChangeTypeFix})
	full := stagingLog(
		changeentry.Entry{Type: changeentry.ChangeTypeFix},
		changeentry.Entry{Type: changeentry.ChangeTypeFeature},
	)

	annotateStagingVersion(out, full, module, []semver.Tag{vTag("v1.2.3")})

	g := out.Groups[0]
	if g.NextVersion != "1.3.0" || g.NextTag != "api-v1.3.0" {
		t.Fatalf("expected 1.3.0 / api-v1.3.0, got %q / %q", g.NextVersion, g.NextTag)
	}
}

// ── end to end, in a real git repository ─────────────────────────────────────

// newTaggedRepo creates a git repository with one released entry tagged
// tag and the given staging entries committed after it.
func newTaggedRepo(t *testing.T, tag string, staging map[string]string) string {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := gitutil.RunGit(root, args...); err != nil {
			t.Skipf("git %v unavailable: %v", args, err)
		}
	}
	git("init", "-q")
	git("config", "user.email", "test@test.com")
	git("config", "user.name", "test")
	git("config", "commit.gpgsign", "false")
	git("config", "tag.gpgsign", "false")

	changesDir := filepath.Join(root, ".changes")
	if err := os.MkdirAll(changesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeEntry(t, changesDir, "feature__first.md", "---\ntype: feature\n---\nFirst.\n")
	// chagg assigns entries to versions by commit date, so the two commits
	// get dates a day apart instead of landing in the same second.
	commit := func(msg, date string) {
		t.Helper()
		git("add", ".")
		c := exec.Command("git", "commit", "-q", "-m", msg)
		c.Dir = root
		c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if out, err := c.CombinedOutput(); err != nil {
			t.Skipf("git commit unavailable: %v\n%s", err, out)
		}
	}
	commit("first", "2026-01-01T10:00:00Z")
	git("tag", tag)

	for name, content := range staging {
		writeEntry(t, changesDir, name, content)
	}
	commit("staging", "2026-01-02T10:00:00Z")
	return root
}

// runInDir runs a chagg command in dir and returns its stdout.
func runInDir(t *testing.T, dir string, cmd *cli.Command, args ...string) string {
	t.Helper()
	t.Chdir(dir)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	root := &cli.Command{Name: "chagg", Flags: []cli.Flag{&cli.BoolFlag{Name: "quiet"}}, Commands: []*cli.Command{cmd}}
	runErr := root.Run(context.Background(), append([]string{"chagg", cmd.Name}, args...))
	_ = w.Close()
	os.Stdout = stdout

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	if runErr != nil {
		t.Fatalf("chagg %s %v: %v\n%s", cmd.Name, args, runErr, buf.String())
	}
	return buf.String()
}

func TestGenerateJSONIncludesNextVersionOnStaging(t *testing.T) {
	root := newTaggedRepo(t, "v1.2.0", map[string]string{
		"fix__small.md":    "---\ntype: fix\n---\nSmall fix.\n",
		"fix__breaking.md": "---\ntype: fix\nbump: major\n---\nBreaking fix.\n",
	})

	out := runInDir(t, root, GenerateCommand(), "--format", "json")

	var doc struct {
		Groups []struct {
			Version     string `json:"version"`
			IsStaging   bool   `json:"isStaging"`
			NextVersion string `json:"next_version"`
			NextTag     string `json:"next_tag"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(doc.Groups) != 2 {
		t.Fatalf("expected staging and v1.2.0, got %+v", doc.Groups)
	}
	staging, released := doc.Groups[0], doc.Groups[1]
	if !staging.IsStaging || staging.NextVersion != "2.0.0" || staging.NextTag != "v2.0.0" {
		t.Fatalf("staging: expected next_version 2.0.0 / next_tag v2.0.0, got %+v", staging)
	}
	if released.NextVersion != "" || released.NextTag != "" {
		t.Fatalf("released group must not carry a next version, got %+v", released)
	}
	if !strings.Contains(out, `"next_version": "2.0.0"`) {
		t.Fatalf("expected snake_case next_version in output:\n%s", out)
	}
}

func TestGenerateJSONNextVersionIgnoresFilters(t *testing.T) {
	root := newTaggedRepo(t, "v1.2.0", map[string]string{
		"fix__small.md":   "---\ntype: fix\n---\nSmall fix.\n",
		"feature__new.md": "---\ntype: feature\n---\nNew thing.\n",
	})

	out := runInDir(t, root, GenerateCommand(), "--format", "json", "--only-staging", "--type", "fix")
	if !strings.Contains(out, `"next_version": "1.3.0"`) {
		t.Fatalf("expected next_version 1.3.0 from all staging changes:\n%s", out)
	}
}

func TestReleaseExplicitBareVersionFollowsVPrefixOfTags(t *testing.T) {
	root := newTaggedRepo(t, "v1.2.0", map[string]string{
		"fix__small.md": "---\ntype: fix\n---\nSmall fix.\n",
	})

	runInDir(t, root, ReleaseCommand(), "1.4.0")

	if _, err := gitutil.RunGit(root, "rev-parse", "-q", "--verify", "refs/tags/v1.4.0"); err != nil {
		tags, _ := gitutil.RunGit(root, "tag")
		t.Fatalf("expected tag v1.4.0, got tags:\n%s", tags)
	}
}

func TestReleaseVersionOnlyWithExplicitVersion(t *testing.T) {
	root := newTaggedRepo(t, "v1.2.0", map[string]string{
		"fix__small.md": "---\ntype: fix\n---\nSmall fix.\n",
	})

	out := runInDir(t, root, ReleaseCommand(), "--version-only", "1.4.0")
	if strings.TrimSpace(out) != "v1.4.0" {
		t.Fatalf("expected v1.4.0, got %q", out)
	}
}
