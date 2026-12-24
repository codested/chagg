package version

import (
	"runtime/debug"
	"strings"
)

// These variables are set at build time via -ldflags.
//
//	go build -ldflags "-X github.com/codested/chagg/internal/version.Version=0.11.0"
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

func init() {
	if info, ok := debug.ReadBuildInfo(); ok && Version == "dev" {
		Version = moduleVersion(info)
	}
}

// moduleVersion returns the version `go install <module>@<version>` built, in the
// spelling of the releases, without "v". A build from a checkout is "dev": Go
// names one after its commit too, but the code may be anything.
func moduleVersion(info *debug.BuildInfo) string {
	if info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	for _, setting := range info.Settings {
		if strings.HasPrefix(setting.Key, "vcs") {
			return "dev"
		}
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}

// Full returns a human-readable version string including commit and date
// when available.
func Full() string {
	s := Version
	if Commit != "unknown" {
		short := Commit
		if len(short) > 7 {
			short = short[:7]
		}
		s += " (" + short
		if Date != "unknown" {
			s += ", " + Date
		}
		s += ")"
	}
	return s
}
