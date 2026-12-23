package keys

import (
	"context"
	"fmt"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
)

type Config struct {
	Process string
	Driver  string
	Transit transit.Config
}

func (cfg Config) unset() error {
	return fmt.Errorf("master key: run kouadm compose up <dir> on a Compose install, or elsewhere set %[1]s_MASTER_KEY_DRIVER to transit, with %[1]s_MASTER_KEY_URL, %[1]s_MASTER_KEY_NAME and %[1]s_MASTER_KEY_TOKEN", cfg.Process)
}

func CheckWithoutToken(cfg Config) error {
	if cfg.Driver != "" && cfg.Driver != "transit" {
		return fmt.Errorf("master key driver %q is unknown: use transit", cfg.Driver)
	}
	if cfg.Driver == "" || cfg.Transit.URL == "" || cfg.Transit.Name == "" {
		return cfg.unset()
	}
	return nil
}

func New(cfg Config) (model.Keys, error) {
	if err := CheckWithoutToken(cfg); err != nil {
		return nil, err
	}
	if cfg.Transit.Token == "" {
		return nil, cfg.unset()
	}
	return transit.New(cfg.Transit)
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	if _, err := New(cfg); err != nil {
		return nil, err
	}
	return transit.Open(ctx, cfg.Transit)
}
