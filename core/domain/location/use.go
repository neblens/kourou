package location

import (
	"errors"
	"fmt"
	"strings"
)

const maxNamedOrganizations = 10

var ErrInUse = errors.New("storage location in use")

type Organization struct{ ID, Name string }

func InUse(holding, attached []Organization) error {
	var reasons []string
	if len(holding) > 0 {
		reasons = append(reasons, "it holds files of "+listed(holding)+": have them delete their builds and cancel their uploads, then retry once their files are removed")
	}
	if len(attached) > 0 {
		reasons = append(reasons, "it is attached to "+listed(attached)+": attach them to another storage location or to default, then retry")
	}
	return fmt.Errorf("%w: %s", ErrInUse, strings.Join(reasons, "; "))
}

func listed(organizations []Organization) string {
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
	return holders
}
