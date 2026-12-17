// Package buildinfo exposes version information injected at build time.
package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// These variables are set with -ldflags at release time.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// Info describes the running binary.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	Date      string `json:"date,omitempty"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// Get returns build information, falling back to VCS data embedded by the Go
// toolchain when the binary was built without release ldflags.
func Get() Info {
	info := Info{
		Version:   Version,
		Commit:    Commit,
		Date:      Date,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	bi, ok := debug.ReadBuildInfo()
	// go install of a tagged module version records the version in the
	// build info instead of the release ldflags.
	if ok && info.Version == "dev" && strings.HasPrefix(bi.Main.Version, "v") && !strings.Contains(bi.Main.Version, "-0.") {
		info.Version = strings.TrimPrefix(bi.Main.Version, "v")
	}
	if info.Commit != "" {
		return info
	}
	if ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if len(s.Value) > 12 {
					info.Commit = s.Value[:12]
				} else {
					info.Commit = s.Value
				}
			case "vcs.time":
				if info.Date == "" {
					info.Date = s.Value
				}
			}
		}
	}
	return info
}

// String renders a one-line version string.
func (i Info) String() string {
	s := i.Version
	if i.Commit != "" {
		s += fmt.Sprintf(" (%s)", i.Commit)
	}
	return s + " " + i.Platform
}
