package organization

import (
	"errors"
	"fmt"
)

var ErrHasBuilds = errors.New("its storage location can no longer change")

func HasBuilds(stored, unfinished int) error {
	return fmt.Errorf("the organization has %s and %s in progress: %w", counted(stored, "build"), counted(unfinished, "upload"), ErrHasBuilds)
}

func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
