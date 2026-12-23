package cmd

import (
	"cmp"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func (s session) show(value any, table func() error) error {
	return cmdline.Show(s.stdout, s.json, value, table)
}

func (s session) showKey(r serviceaccount.Registered, notes ...string) error {
	return s.show(r, func() error {
		if err := writeServiceAccounts(s.stdout, r.ServiceAccount); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(s.stdout, r.Key); err != nil {
			return err
		}
		for _, note := range append([]string{"This key is shown once: store it now."}, notes...) {
			_, _ = fmt.Fprintln(s.stderr, note)
		}
		return nil
	})
}

func writeOrganizations(w io.Writer, list ...organization.Organization) error {
	rows := []string{"ID\tNAME\tCREATED\tMAX FILE SIZE\tSTORAGE LIMIT\tDOWNLOAD LIMIT\tUSED\tNOTIFICATION RETRIES\tPENDING NOTIFICATIONS\tREPLAY NOTIFICATIONS\tLOCATION"}
	for _, o := range list {
		rows = append(rows, strings.Join([]string{o.ID, o.Name, cmdline.Timestamp(o.CreatedAt), formatOrDefault(o.MaxFileSize, cmdline.FormatSize), cmdline.FormatLimit(o.StorageLimit), cmdline.FormatLimit(o.DownloadLimit), cmdline.FormatSize(o.UsedStorage), strconv.Itoa(o.NotificationRetries), formatOrDefault(o.MaxPendingNotifications, strconv.Itoa), formatOrDefault(o.MaxReplayNotifications, strconv.Itoa), o.StorageLocation}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeLimits(w io.Writer, list ...organization.Organization) error {
	rows := []string{"ID\tNAME\tMAX FILE SIZE\tSTORAGE LIMIT\tDOWNLOAD LIMIT\tPENDING NOTIFICATIONS\tREPLAY NOTIFICATIONS\tRATE LIMITS"}
	for _, o := range list {
		rows = append(rows, strings.Join([]string{o.ID, o.Name, formatOrDefault(o.MaxFileSize, cmdline.FormatSize), cmdline.FormatLimit(o.StorageLimit), cmdline.FormatLimit(o.DownloadLimit), formatOrDefault(o.MaxPendingNotifications, strconv.Itoa), formatOrDefault(o.MaxReplayNotifications, strconv.Itoa), formatRates(o.RateLimits)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func formatRates(rates map[string]organization.Rate) string {
	var set []string
	for _, family := range organization.RateFamilies {
		if rate, ok := rates[family]; ok {
			set = append(set, family+"="+rate.String())
		}
	}
	if len(set) == 0 {
		return "-"
	}
	return strings.Join(set, " ")
}

func formatOrDefault[T any](value *T, format func(T) string) string {
	if value == nil {
		return "default"
	}
	return format(*value)
}

func writeUsage(w io.Writer, list ...organization.Usage) error {
	rows := []string{"ID\tNAME\tMONTH\tDOWNLOADED\tDOWNLOAD LIMIT"}
	for _, u := range list {
		rows = append(rows, strings.Join([]string{u.OrganizationID, u.Name, u.Month, cmdline.FormatSize(u.DownloadedBytes), cmdline.FormatLimit(u.DownloadLimit)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeServiceAccounts(w io.Writer, list ...serviceaccount.ServiceAccount) error {
	rows := []string{"ID\tNAME\tCREATED\tWITHDRAWN\tOLD KEY UNTIL"}
	for _, s := range list {
		rows = append(rows, strings.Join([]string{s.ID, s.Name, cmdline.Timestamp(s.CreatedAt), optionalTimestamp(s.WithdrawnAt), optionalTimestamp(s.PreviousKeyExpiresAt)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeLocations(w io.Writer, list ...location.Location) error {
	rows := []string{"ID\tNAME\tBUCKET\tREGION\tENDPOINT\tCREATED"}
	for _, l := range list {
		rows = append(rows, strings.Join([]string{l.ID, l.Name, l.Bucket, l.Region, cmp.Or(l.Endpoint, "-"), cmdline.Timestamp(l.CreatedAt)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeOperators(w io.Writer, list ...operator.Operator) error {
	rows := []string{"NAME\tFINGERPRINT\tCREATED\tREVOKED"}
	for _, o := range list {
		rows = append(rows, strings.Join([]string{o.Name, o.Fingerprint, cmdline.Timestamp(o.CreatedAt), optionalTimestamp(o.RevokedAt)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func optionalTimestamp(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return cmdline.Timestamp(*t)
}
