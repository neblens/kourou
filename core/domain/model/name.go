package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const maxNameLength = 64

var (
	ErrInvalidName = errors.New("invalid name")

	errInvalidModelName   = fmt.Errorf("%w: model name must be 1 to %d characters of A-Z, a-z, 0-9, space, '_' or '-', with at least one letter or digit", ErrInvalidName, maxNameLength)
	errInvalidVersionName = fmt.Errorf("%w: version name must be 1 to %d characters of A-Z, a-z, 0-9, '.' or '-'", ErrInvalidName, maxNameLength)
	modelName             = regexp.MustCompile(fmt.Sprintf(`^[A-Za-z0-9 _-]{1,%d}$`, maxNameLength))
	versionName           = regexp.MustCompile(fmt.Sprintf(`^[A-Za-z0-9.-]{1,%d}$`, maxNameLength))
	slugSeparators        = regexp.MustCompile(`[ _-]+`)
)

func modelSlug(name string) (string, error) {
	slug := strings.Trim(slugSeparators.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if !modelName.MatchString(name) || slug == "" {
		return "", errInvalidModelName
	}
	return slug, nil
}

func validVersionName(name string) error {
	if !versionName.MatchString(name) {
		return errInvalidVersionName
	}
	return nil
}
