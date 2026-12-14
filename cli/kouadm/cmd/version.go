package cmd

import (
	"errors"
	"fmt"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

func imageVersion(flag string) (string, error) {
	if flag != "" {
		if !cmdline.ImageTag.MatchString(flag) {
			return "", fmt.Errorf("--version %q is not an image tag", flag)
		}
		return flag, nil
	}
	if release := cmdline.Release(); release != "" {
		return release, nil
	}
	return "", errors.New("kouadm is not a release build, so pass --version with the release tag the images use, such as v1.2.0")
}
