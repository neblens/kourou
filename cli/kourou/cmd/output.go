package cmd

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

func writeModels(w io.Writer, list ...model.Model) error {
	rows := []string{"ID\tNAME\tCREATED\tBUILDS\tTAGS"}
	for _, m := range list {
		builds := make([]string, 0, len(m.Builds))
		for _, b := range m.Builds {
			builds = append(builds, b.Runtime+":"+strings.Join(b.Quantizations, ","))
		}
		tags := make([]string, 0, len(m.Tags))
		for _, key := range slices.Sorted(maps.Keys(m.Tags)) {
			tags = append(tags, key+"="+m.Tags[key])
		}
		rows = append(rows, strings.Join([]string{m.ID, m.Name, cmdline.Timestamp(m.CreatedAt), orDash(strings.Join(builds, ";")), orDash(strings.Join(tags, ","))}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeVersions(w io.Writer, list ...model.Version) error {
	rows := []string{"ID\tNAME\tCREATED\tPROTECTED"}
	for _, v := range list {
		rows = append(rows, strings.Join([]string{v.ID, v.Name, cmdline.Timestamp(v.CreatedAt), yesNo(v.Protected)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeBuilds(w io.Writer, list ...model.Build) error {
	rows := []string{"ID\tRUNTIME\tQUANTIZATION\tSIZE\tSHA256\tCREATED\tLOCATION\tENCRYPTED"}
	for _, b := range list {
		rows = append(rows, strings.Join([]string{b.ID, b.Runtime, b.Quantization, cmdline.FormatSize(b.Size), b.SHA256, cmdline.Timestamp(b.CreatedAt), b.Location, yesNo(b.Encrypted)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeUploadStatus(w io.Writer, s model.UploadStatus) error {
	return cmdline.WriteTable(w, []string{
		"ID\tSTATE\tRECEIVED\tSIZE\tEXPIRES",
		strings.Join([]string{s.ID, s.State, cmdline.FormatSize(s.Received), cmdline.FormatSize(s.Size), cmdline.Timestamp(s.UploadExpiresAt)}, "\t"),
	})
}

func writeLink(w io.Writer, l kourou.Link) error {
	return cmdline.WriteTable(w, []string{"URL\tEXPIRES", l.URL + "\t" + cmdline.Timestamp(l.ExpiresAt)})
}

func writeKeyStorage(w io.Writer, s model.KeyStorage) error {
	rows := []string{"VALUE\tUSED STORAGE\tLIMIT\tDOWNLOAD LIMIT"}
	for _, v := range s.Values {
		rows = append(rows, strings.Join([]string{v.Value, cmdline.FormatSize(v.UsedStorage), cmdline.FormatLimit(v.StorageLimit), cmdline.FormatLimit(v.DownloadLimit)}, "\t"))
	}
	rows = append(rows, "(untagged)\t"+cmdline.FormatSize(s.Untagged)+"\t\t")
	if err := cmdline.WriteTable(w, rows); err != nil {
		return err
	}
	var months []string
	for _, v := range s.Values {
		months = append(months, monthRows(v.Value, v.Months)...)
	}
	return writeMonths(w, months)
}

func writeTagStorage(w io.Writer, s model.TagStorage) error {
	rows := []string{"ID\tNAME\tUSED STORAGE"}
	for _, m := range s.Models {
		rows = append(rows, strings.Join([]string{m.ID, m.Name, cmdline.FormatSize(m.UsedStorage)}, "\t"))
	}
	rows = append(rows, "(total)\t\t"+cmdline.FormatSize(s.UsedStorage), "(limit)\t\t"+cmdline.FormatLimit(s.StorageLimit), "(remaining)\t\t"+cmdline.FormatLimit(s.RemainingStorage), "(download limit)\t\t"+cmdline.FormatLimit(s.DownloadLimit))
	if err := cmdline.WriteTable(w, rows); err != nil {
		return err
	}
	return writeMonths(w, monthRows(s.Value, s.Months))
}

func monthRows(value string, months []model.MonthUsage) []string {
	rows := make([]string, 0, len(months))
	for _, m := range months {
		rows = append(rows, strings.Join([]string{value, m.Month, cmdline.FormatSize(m.DownloadedBytes), cmdline.FormatSize(m.StoredBytes)}, "\t"))
	}
	return rows
}

func writeMonths(w io.Writer, rows []string) error {
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	return cmdline.WriteTable(w, append([]string{"VALUE\tMONTH\tDOWNLOADED\tSTORED"}, rows...))
}

func writeStorage(w io.Writer, s model.OrganizationStorage) error {
	return cmdline.WriteTable(w, []string{"USED\tLIMIT\tREMAINING\tLOCATION\tREGION", strings.Join([]string{cmdline.FormatSize(s.UsedStorage), cmdline.FormatLimit(s.StorageLimit), cmdline.FormatLimit(s.RemainingStorage), orDash(s.Location), orDash(s.Region)}, "\t")})
}

func writeFormats(w io.Writer, f model.Formats) error {
	rows := []string{"RUNTIME\tQUANTIZATIONS"}
	for _, runtime := range slices.Sorted(maps.Keys(f.Uploads)) {
		rows = append(rows, runtime+"\t"+strings.Join(f.Uploads[runtime], ","))
	}
	return cmdline.WriteTable(w, rows)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func writeSubscriptions(w io.Writer, list ...subscription.Subscription) error {
	rows := []string{"ID\tURL\tCREATED"}
	for _, s := range list {
		rows = append(rows, strings.Join([]string{s.ID, s.URL, cmdline.Timestamp(s.CreatedAt)}, "\t"))
	}
	return cmdline.WriteTable(w, rows)
}

func writeNotificationSettings(w io.Writer, s subscription.Settings) error {
	last := fmt.Sprintf("%dh", int(subscription.RetryAfterEvent(s.Retries).Hours()))
	return cmdline.WriteTable(w, []string{"RETRIES\tLAST RETRY AFTER THE EVENT", strconv.Itoa(s.Retries) + "\t" + last})
}

func writeReplayed(w io.Writer, r subscription.Replayed) error {
	resume := "-"
	if !r.ResumeFrom.IsZero() {
		resume = r.ResumeFrom.UTC().Format(time.RFC3339Nano)
	}
	return cmdline.WriteTable(w, []string{"QUEUED\tRESUME FROM", strconv.Itoa(r.Queued) + "\t" + resume})
}

func writeNewSubscription(w io.Writer, s subscription.Subscription) error {
	return cmdline.WriteTable(w, []string{"ID\tURL\tSECRET\tCREATED", strings.Join([]string{s.ID, s.URL, s.Secret, cmdline.Timestamp(s.CreatedAt)}, "\t")})
}
