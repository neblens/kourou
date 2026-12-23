package location

import (
	"errors"
	"fmt"
	"strings"
)

const maxNamedOrganizations = 10

var ErrInUse = errors.New("storage location in use")

type Organization struct{ ID, Name string }

func InUse(organizations []Organization) error {
	named := organizations[:min(len(organizations), maxNamedOrganizations)]
	names := make([]string, len(named))
	for i, o := range named {
		names[i] = o.Name + " (" + o.ID + ")"
	}
	holders := strings.Join(names, ", ")
	switch more := len(organizations) - len(named); more {
	case 0:
	case 1:
		holders += " and 1 more organization"
	default:
		holders += fmt.Sprintf(" and %d more organizations", more)
	}
	return fmt.Errorf("%w: it holds files of %s: have them delete their builds and cancel their uploads, then retry once their files are removed", ErrInUse, holders)
}
