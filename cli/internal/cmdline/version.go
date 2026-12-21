package cmdline

import (
	"cmp"
	"regexp"
	"runtime/debug"
)

var (
	version       string
	ImageTag      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)
)

func Release() string {
	release := version
	if info, ok := debug.ReadBuildInfo(); ok && release == "" {
		release = info.Main.Version
	}
	if !ImageTag.MatchString(release) || pseudoVersion.MatchString(release) {
		return ""
	}
	return release
}

func Version() string {
	return cmp.Or(Release(), "dev")
}
