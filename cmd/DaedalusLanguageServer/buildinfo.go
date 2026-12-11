package main

import (
	"log/slog"
	"os"
	"runtime/debug"
	"time"
)

// buildTime is the time of the build. Go does not record it, release builds set it with
// -ldflags "-X main.buildTime=2006-01-02T15:04:05Z"
var buildTime string

// builtAt returns when the program was built, or "unknown".
func builtAt() string {
	if buildTime != "" {
		return buildTime
	}
	// without the flag, the time the executable was written is the next best thing
	if exe, err := os.Executable(); err == nil {
		if stat, err := os.Stat(exe); err == nil {
			return stat.ModTime().UTC().Format(time.RFC3339)
		}
	}
	return "unknown"
}

// revision returns the commit the program was built from, marked as "-dirty"
// if there were uncommitted changes, and the time of that commit.
func revision(settings []debug.BuildSetting) (rev, committedAt string) {
	dirty := false
	for _, v := range settings {
		switch v.Key {
		case "vcs.revision":
			rev = v.Value[:min(len(v.Value), 7)]
		case "vcs.time":
			committedAt = v.Value
		case "vcs.modified":
			dirty = v.Value == "true"
		}
	}
	if rev != "" && dirty {
		rev += "-dirty"
	}
	return rev, committedAt
}

func logBuildInfo(log *slog.Logger) {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	rev, committedAt := revision(bi.Settings)
	log.Info("Running", "revision", rev, "go_version", bi.GoVersion, "built_at", builtAt(), "committed_at", committedAt)
}
