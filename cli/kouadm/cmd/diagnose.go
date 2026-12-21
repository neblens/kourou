package cmd

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/install"
)

type diagnosticFile struct {
	Kouadm  string              `json:"kouadm"`
	Install *install.Diagnostic `json:"install,omitempty"`
	Error   string              `json:"error,omitempty"`
}

func diagnose(ctx context.Context, s session, args []string) error {
	path := args[0]
	file := diagnosticFile{Kouadm: cmdline.Version()}
	d, callErr := s.client.Diagnostic(ctx)
	if callErr != nil {
		file.Error = callErr.Error()
	} else {
		file.Install = &d
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := cmdline.WriteAllNew(cmdline.NewFile{Path: path, Data: append(data, '\n')}); err != nil {
		return err
	}
	if callErr != nil {
		return fmt.Errorf("%w (recorded in %s)", callErr, path)
	}
	_, err = fmt.Fprintln(s.stdout, "Wrote", path)
	return err
}
