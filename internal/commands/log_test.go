package commands

import (
	"testing"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/changelog"
	"github.com/codested/chagg/internal/semver"
)

func TestComputeVersionHintsNoTagsNoStaging(t *testing.T) {
	cl := &changelog.ChangeLog{Module: changeentry.ModuleConfig{Name: "default"}}

	hints := computeVersionHints(changeentry.ModuleConfig{}, nil, cl)
	if hints.latest != "none" {
		t.Fatalf("expected latest none, got %q", hints.latest)
	}
	if hints.next != "" {
		t.Fatalf("expected no next version, got %q", hints.next)
	}
}

func TestComputeVersionHintsNoTagsWithStaging(t *testing.T) {
	cl := &changelog.ChangeLog{
		Groups: []changelog.VersionGroup{{
			Version: "staging",
			TypeGroups: []changelog.TypeGroup{{
				Entries: []changelog.EntryWithMeta{{
					Entry: changeentry.Entry{Type: changeentry.ChangeTypeFix},
				}},
			}},
		}},
	}

	hints := computeVersionHints(changeentry.ModuleConfig{TagPrefix: "msal-react-"}, nil, cl)
	if hints.latest != "none" {
		t.Fatalf("expected latest none, got %q", hints.latest)
	}
	if hints.next != "msal-react-0.1.0" {
		t.Fatalf("expected msal-react-0.1.0, got %q", hints.next)
	}
}

func TestComputeVersionHintsWithLatestTagAndStaging(t *testing.T) {
	tags := []semver.Tag{{
		Name:       "v1.2.3",
		Version:    semver.SemVersion{Major: 1, Minor: 2, Patch: 3},
		HasVPrefix: true,
	}}
	cl := &changelog.ChangeLog{
		Groups: []changelog.VersionGroup{{
			Version: "staging",
			TypeGroups: []changelog.TypeGroup{{
				Entries: []changelog.EntryWithMeta{{
					Entry: changeentry.Entry{Type: changeentry.ChangeTypeFeature},
				}},
			}},
		}},
	}

	hints := computeVersionHints(changeentry.ModuleConfig{}, tags, cl)
	if hints.latest != "v1.2.3" {
		t.Fatalf("expected latest v1.2.3, got %q", hints.latest)
	}
	if hints.next != "v1.3.0" {
		t.Fatalf("expected v1.3.0, got %q", hints.next)
	}
}
