package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const restartNotice = "Restarting Kourou: transfers in progress are cut, and clients resume them.\n"

func restartCommand(s *session) *cobra.Command {
	return leaf(s, "restart <dir>", "Restart Kourou so it reads .env and secrets again, leaving its OpenBao running, and check that both APIs answer", restartCompose, cmdline.ExactArgs("dir"))
}

func restartCompose(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	if !p.hasKeyService() {
		return fmt.Errorf("%s has no key service yet, so it is not restarted: %s", dir, setUpOpenBao(dir))
	}
	p, rootToken, err := s.prepareOpenBao(ctx, dir, p)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(s.stderr, restartNotice); err != nil {
		return err
	}
	return s.startProject(ctx, dir, p, rootToken, append([]string{"--force-recreate"}, masterKeyServices...)...)
}
