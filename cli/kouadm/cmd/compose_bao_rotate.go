package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	createRewrapToken = readBaoToken + `export BAO_NAMESPACE="$1" && bao policy read "$0" >/dev/null && bao token create -policy="$0" -ttl=1h -field=token`
	rotateMasterKey   = readBaoToken + `bao write -f "$0/keys/$1/rotate"`
	rotatedSteps      = `The master key of %[1]s is rotated, and %[2]s holds a copy of OpenBao that opens everything stored.
Next:
  back up now with kouadm compose backup %[1]s <archive>, since a copy of OpenBao taken earlier opens nothing stored from now on
`
)

func rotateCommand(s *session) *cobra.Command {
	return leaf(s, "rotate <dir>", "Rotate the master key while Kourou runs, asking for the OpenBao root token: copy OpenBao into <dir> before and after, then rewrap what Kourou stores without rewriting a build", rotateOpenBao, cmdline.ExactArgs("dir"))
}

func rotateOpenBao(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	bao, encrypted := p.openBao()
	if !encrypted {
		return fmt.Errorf("%s runs no OpenBao, so it has no master key to rotate", dir)
	}
	if err := s.startOpenBao(ctx, dir, bao); err != nil {
		return err
	}
	rootToken, err := s.readRootToken(ctx, setUpRootAsk)
	if err != nil {
		return err
	}
	rewrapToken, err := s.runInOpenBao(ctx, dir, bao, rootToken+"\n", createRewrapToken, bao.key+"-rewrap", bao.namespace)
	if err != nil {
		return fmt.Errorf("create the rewrap's token with the root token: %w", err)
	}
	copyPath := filepath.Join(dir, openBaoCopyName)
	if err := s.refreshOpenBaoCopy(ctx, dir, bao, rootToken, copyPath); err != nil {
		return fmt.Errorf("%w: the master key is not rotated", err)
	}
	if _, err := s.runInOpenBao(ctx, dir, bao, rootToken+"\n", rotateMasterKey, bao.mount, bao.key); err != nil {
		return fmt.Errorf("rotate the master key: %w: it may be rotated already, and then %s opens nothing stored from now on: rerun this command", err, copyPath)
	}
	if err := s.refreshOpenBaoCopy(ctx, dir, bao, rootToken, copyPath); err != nil {
		return fmt.Errorf("%w: the master key is rotated, but %s opens nothing stored from now on: rerun this command", err, copyPath)
	}
	// shortcut: a rerun rotates again and restarts the rewrap, so one longer than its token's hour never ends, resume without rotating once an install holds a million builds.
	if err := s.run(ctx, []string{migrateTokenKey + "=" + rewrapToken}, "docker", composeArgs(dir, "run", "--rm", "migrate", "master-key", "rewrap"), nil, s.stdout, s.stderr); err != nil {
		return fmt.Errorf("rewrap what Kourou stores: %w: the master key is rotated and OpenBao keeps its old versions: fix what is printed above, then rerun this command", err)
	}
	_, err = fmt.Fprintf(s.stdout, rotatedSteps, dir, copyPath)
	return err
}

func (s session) refreshOpenBaoCopy(ctx context.Context, dir string, bao openBao, rootToken, path string) error {
	temp, err := os.CreateTemp(dir, openBaoCopyTemp)
	if err != nil {
		return err
	}
	if err = errors.Join(s.copyOpenBao(ctx, dir, bao, rootToken, temp), temp.Sync(), temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return nil
}
