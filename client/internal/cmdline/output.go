package cmdline

import (
	"encoding/json"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

func Show(w io.Writer, asJSON bool, value any, table func() error) error {
	if !asJSON {
		return table()
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func WriteTable(w io.Writer, rows []string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := io.WriteString(tw, strings.Join(rows, "\n")+"\n"); err != nil {
		return err
	}
	return tw.Flush()
}

func Timestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
