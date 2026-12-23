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

func New(cfg Config) (model.Keys, error) {
	return pick(cfg, transit.New)
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	return pick(cfg, func(cfg transit.Config) (model.Keys, error) { return transit.Open(ctx, cfg) })
}

func pick(cfg Config, open func(transit.Config) (model.Keys, error)) (model.Keys, error) {
	switch cfg.Driver {
	case "":
		if cfg.Transit != (transit.Config{}) {
			return nil, errors.New("master key: set the master key driver to transit, or unset the other master key variables")
		}
		return nil, nil
	case "transit":
		return open(cfg.Transit)
	default:
		return nil, fmt.Errorf("master key driver %q is unknown: use transit", cfg.Driver)
	}
}
