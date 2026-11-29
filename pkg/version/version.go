// Package version holds build metadata injected via -ldflags.
package version

var (
	// Version is the release version.
	Version = "dev"
	// GitCommit is the short commit hash (legacy alias).
	GitCommit = "unknown"
	// Commit is the commit hash injected by GoReleaser.
	Commit = "none"
	// BuildDate is the build date injected by GoReleaser.
	BuildDate = "unknown"
)
