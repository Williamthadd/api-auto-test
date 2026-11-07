// Package version exposes build metadata. Version and Commit are injected at
// build time via -ldflags; Commit falls back to the VCS revision embedded by
// the Go toolchain.
package version

import (
	"runtime"
	"runtime/debug"
)

// Build metadata, overridable with:
//
//	-ldflags "-X github.com/williamthadd/api-auto-test/apps/api/internal/version.Version=v1.2.3"
var (
	Version = "dev"
	Commit  = ""
)

// Info describes the running build.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Go      string `json:"go"`
}

// Get returns the build metadata of the running binary.
func Get() Info {
	info := Info{Version: Version, Commit: Commit, Go: runtime.Version()}
	if info.Commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" {
					info.Commit = s.Value
				}
			}
		}
	}
	if len(info.Commit) > 12 {
		info.Commit = info.Commit[:12]
	}
	return info
}
