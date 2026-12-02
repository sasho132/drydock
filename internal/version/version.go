// Package version exposes build metadata for drydock.
package version

import "runtime/debug"

// unset marks a value that no build step provided.
const unset = "unknown"

// These values are set at build time via -ldflags by make and the Docker
// build. Values left unset are filled from the build information Go records
// in every binary, which covers go install and plain go build.
var (
	// Version is the semantic version of the build.
	Version = "dev"
	// Commit is the git commit the binary was built from.
	Commit = unset
	// Date is the build date in RFC3339 format; when only Go's build
	// information is available, the time of the commit.
	Date = unset
)

func init() {
	if info, ok := debug.ReadBuildInfo(); ok {
		Version, Commit, Date = fromBuildInfo(info, Version, Commit, Date)
	}
}

// fromBuildInfo fills the values the linker did not set.
func fromBuildInfo(info *debug.BuildInfo, version, commit, date string) (string, string, string) {
	if version == "" || version == "dev" {
		// "(devel)" is all Go knows for a build outside version control.
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = v
		}
	}
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision" && (commit == "" || commit == unset):
			commit = s.Value
			if len(commit) > 7 {
				commit = commit[:7] // as git rev-parse --short
			}
		case s.Key == "vcs.time" && (date == "" || date == unset):
			date = s.Value
		}
	}
	return version, commit, date
}

// UserAgent is sent to registries and the Docker daemon.
func UserAgent() string { return "drydock/" + Version }
