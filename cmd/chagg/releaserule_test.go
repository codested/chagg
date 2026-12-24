package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type releaseRule struct {
	Commit          string  `json:"commit"`
	TagPrefix       string  `json:"tag_prefix"`
	VPrefix         bool    `json:"v_prefix"`
	CreateTag       bool    `json:"create_tag"`
	AliasTags       bool    `json:"alias_tags"`
	LatestStableTag *string `json:"latest_stable_tag"`
	Config          struct {
		Path string  `json:"path"`
		Blob *string `json:"blob"`
	} `json:"config"`
}

type stagingJSON struct {
	Groups []struct {
		NextTag string `json:"next_tag"`
	} `json:"groups"`
	ReleaseRule *releaseRule `json:"release_rule"`
}

// generate reads the JSON of `chagg generate` run in dir of the repository.
func (r *repo) generate(dir string, args ...string) stagingJSON {
	r.t.Helper()
	got := runChagg(r.t, filepath.Join(r.dir, dir), nil, append([]string{"generate", "--format", "json"}, args...)...)
	var doc stagingJSON
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		r.t.Fatalf("%v\n%s%s", err, got.stdout, got.stderr)
	}
	return doc
}

func (r *repo) tagsAtHead() []string {
	r.t.Helper()
	return strings.Fields(r.git("tag", "--points-at", "HEAD"))
}

// The rule in the JSON, the suggested tag and the tags `chagg release` really
// creates agree, in every case of the table that chagg-service tests too.
func TestReleaseTagsTable(t *testing.T) {
	data, err := os.ReadFile("testdata/release-tags.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name, Module string
			Config       *string
			Tags         []string
			Rule         releaseRule
			NextTag      string `json:"next_tag"`
			Version      string
			Creates      []string
		}
	}
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range table.Cases {
		t.Run(c.Name, func(t *testing.T) {
			r := newRepo(t)
			r.write("README.md", "shop\n")
			if c.Config != nil {
				r.write(".chagg.yaml", *c.Config)
			}
			r.git("add", "-A")
			r.git("commit", "-q", "-m", "first")
			for _, tag := range c.Tags {
				r.git("tag", tag)
			}
			r.write(filepath.Join(c.Module, ".changes/fix__cart.md"), "Cart\n")
			r.git("add", "-A")
			r.git("commit", "-q", "-m", "cart")

			doc := r.generate(c.Module, "--only-staging")
			if doc.ReleaseRule == nil {
				t.Fatal("no release_rule")
			}
			want := c.Rule
			want.Commit = r.git("rev-parse", "HEAD")
			want.Config.Path = ".chagg.yaml"
			if c.Config != nil {
				blob := r.git("rev-parse", "HEAD:.chagg.yaml")
				want.Config.Blob = &blob
			}
			if !reflect.DeepEqual(*doc.ReleaseRule, want) {
				got, _ := json.Marshal(doc.ReleaseRule)
				wanted, _ := json.Marshal(want)
				t.Errorf("rule\n got %s\nwant %s", got, wanted)
			}
			if doc.Groups[0].NextTag != c.NextTag {
				t.Errorf("next_tag: got %s, want %s", doc.Groups[0].NextTag, c.NextTag)
			}

			dir := filepath.Join(r.dir, c.Module)
			suggested := runChagg(t, dir, nil, "-q", "release", "--version-only")
			if got := c.Rule.TagPrefix + strings.TrimSpace(suggested.stdout); got != c.NextTag {
				t.Errorf("release without a version: got %s, want %s", got, c.NextTag)
			}
			released := runChagg(t, dir, nil, "release", c.Version)
			if c.Rule.CreateTag != (released.code == 0) {
				t.Errorf("create_tag is %v, but release ended with %d: %s", c.Rule.CreateTag, released.code, released.stderr)
			}
			if got := r.tagsAtHead(); !slices.Equal(got, append([]string{}, c.Creates...)) {
				t.Errorf("release %s created %v, want %v", c.Version, got, c.Creates)
			}
		})
	}
}

func TestReleaseRuleOnlyWithStaging(t *testing.T) {
	r := newRepo(t)
	if rule := r.emptyRule(); rule != nil {
		t.Errorf("without a commit: %+v", rule)
	}
	r.entry("fix__cart")
	r.git("tag", "1.0.0")

	// Nothing unreleased is something to report, too.
	if rule := r.generate(".", "--only-staging").ReleaseRule; rule == nil || *rule.LatestStableTag != "1.0.0" {
		t.Errorf("without staging changes: %+v", rule)
	}
	if r.generate(".", "-n", "0").ReleaseRule == nil {
		t.Error("the full history has no rule")
	}
	if rule := r.generate(".", "-n", "0", "--show-staging=false").ReleaseRule; rule != nil {
		t.Errorf("releases only: %+v", rule)
	}
}

func (r *repo) emptyRule() *releaseRule {
	r.write(".changes/fix__cart.md", "Cart\n")
	return r.generate(".", "--only-staging").ReleaseRule
}

func TestReleaseRuleConfigFile(t *testing.T) {
	r := newRepo(t)
	r.write("chagg.yml", "release: {v-prefix: always}\n")
	r.entry("fix__cart")
	config := r.generate(".", "--only-staging").ReleaseRule.Config
	committed := r.git("rev-parse", "HEAD:chagg.yml")
	if config.Path != "chagg.yml" || config.Blob == nil || *config.Blob != committed {
		t.Fatalf("got %+v, want chagg.yml %s", config, committed)
	}
	// The rule comes from the changed file, so it must not carry the blob of
	// the commit.
	r.write("chagg.yml", "release: {v-prefix: never}\n")
	if config := r.generate(".", "--only-staging").ReleaseRule.Config; *config.Blob == committed {
		t.Fatal("an edited config passes for the committed one")
	}
}
