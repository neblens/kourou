package cli

import (
	"io"
	"strings"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func (s session) show(value any, table func() error) error {
	return cmdline.Show(s.stdout, s.json, value, table)
}

func writeOrganisations(w io.Writer, list ...organisation.Organisation) error {
	rows := []string{"ID\tNAME\tCREATED\tMAX FILE SIZE\tSTORAGE LIMIT\tDOWNLOAD LIMIT\tUSED"}
	for _, o := range list {
		rows = append(rows, strings.Join([]string{o.ID, o.Name, cmdline.Timestamp(o.CreatedAt), formatCap(o.MaxFileSize), cmdline.FormatLimit(o.StorageLimit), cmdline.FormatLimit(o.DownloadLimit), cmdline.FormatSize(o.UsedStorage)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeLimits(w io.Writer, list ...organisation.Organisation) error {
	rows := []string{"ID\tNAME\tMAX FILE SIZE\tSTORAGE LIMIT\tDOWNLOAD LIMIT"}
	for _, o := range list {
		rows = append(rows, strings.Join([]string{o.ID, o.Name, formatCap(o.MaxFileSize), cmdline.FormatLimit(o.StorageLimit), cmdline.FormatLimit(o.DownloadLimit)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func formatCap(size *int64) string {
	if size == nil {
		return "default"
	}
	return cmdline.FormatSize(*size)
}

func writeUsage(w io.Writer, list ...organisation.Usage) error {
	rows := []string{"ID\tNAME\tMONTH\tDOWNLOADED\tDOWNLOAD LIMIT"}
	for _, u := range list {
		rows = append(rows, strings.Join([]string{u.OrganisationID, u.Name, u.Month, cmdline.FormatSize(u.DownloadedBytes), cmdline.FormatLimit(u.DownloadLimit)}, "\t"))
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
