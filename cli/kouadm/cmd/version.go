package cmd

import (
	"errors"
	"fmt"
	"regexp"
	"runtime/debug"
)

var (
	version       string
	imageTag      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)
)

func imageVersion(flag string) (string, error) {
	if flag != "" {
		if !imageTag.MatchString(flag) {
			return "", fmt.Errorf("--version %q is not an image tag", flag)
		}
		return flag, nil
	}
	release := version
	if info, ok := debug.ReadBuildInfo(); ok && release == "" {
		release = info.Main.Version
	}
	if !imageTag.MatchString(release) || pseudoVersion.MatchString(release) {
		return "", errors.New("kouadm is not a release build, so pass --version with the release tag the images use, such as v1.2.0")
	}
	return release, nil
}
