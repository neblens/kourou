package keys

import (
	"context"
	"errors"
	"fmt"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
)

type Config struct {
	Driver  string
	Transit transit.Config
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	switch cfg.Driver {
	case "":
		if cfg.Transit != (transit.Config{}) {
			return nil, errors.New("master key: set the master key driver to transit, or unset the other master key variables")
		}
		return nil, nil
	case "transit":
		return transit.Open(ctx, cfg.Transit)
	default:
		return nil, fmt.Errorf("master key driver %q is unknown: use transit", cfg.Driver)
	}
}
