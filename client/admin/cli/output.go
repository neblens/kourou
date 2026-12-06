package cli

import (
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func (s session) show(value any, table func() error) error {
	if !s.json {
		return table()
	}
	encoder := json.NewEncoder(s.stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func writeOrganisations(w io.Writer, list ...organisation.Organisation) error {
	rows := []string{"ID\tNAME\tCREATED\tMAX ARCHIVE SIZE"}
	for _, o := range list {
		size := "default"
		if o.MaxArchiveSize != nil {
			size = strconv.FormatInt(*o.MaxArchiveSize, 10)
		}
		rows = append(rows, strings.Join([]string{o.ID, o.Name, timestamp(o.CreatedAt), size}, "\t"))
	}
	return writeTable(w, rows)
}

func writeServiceAccounts(w io.Writer, list ...serviceaccount.ServiceAccount) error {
	rows := []string{"ID\tNAME\tCREATED\tWITHDRAWN"}
	for _, s := range list {
		withdrawn := "-"
		if s.WithdrawnAt != nil {
			withdrawn = timestamp(*s.WithdrawnAt)
		}
		rows = append(rows, strings.Join([]string{s.ID, s.Name, timestamp(s.CreatedAt), withdrawn}, "\t"))
	}
	return writeTable(w, rows)
}

func writeTable(w io.Writer, rows []string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := io.WriteString(tw, strings.Join(rows, "\n")+"\n"); err != nil {
		return err
	}
	return tw.Flush()
}

func timestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
