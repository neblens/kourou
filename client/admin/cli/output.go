package cli

import (
	"io"
	"strconv"
	"strings"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func (s session) show(value any, table func() error) error {
	return cmdline.Show(s.stdout, s.json, value, table)
}

func writeOrganisations(w io.Writer, list ...organisation.Organisation) error {
	rows := []string{"ID\tNAME\tCREATED\tMAX FILE SIZE"}
	for _, o := range list {
		size := "default"
		if o.MaxFileSize != nil {
			size = strconv.FormatInt(*o.MaxFileSize, 10)
		}
		rows = append(rows, strings.Join([]string{o.ID, o.Name, cmdline.Timestamp(o.CreatedAt), size}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeServiceAccounts(w io.Writer, list ...serviceaccount.ServiceAccount) error {
	rows := []string{"ID\tNAME\tCREATED\tWITHDRAWN"}
	for _, s := range list {
		withdrawn := "-"
		if s.WithdrawnAt != nil {
			withdrawn = cmdline.Timestamp(*s.WithdrawnAt)
		}
		rows = append(rows, strings.Join([]string{s.ID, s.Name, cmdline.Timestamp(s.CreatedAt), withdrawn}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}
