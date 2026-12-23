package install

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/subscription"
)

// three sweeps, so one slow sweep never reads as a stopped loop
const LateAfter = 3 * job.SweepInterval

type Diagnostic struct {
	Version          string      `json:"version"`
	Schema           string      `json:"schema"`
	Database         Check       `json:"database"`
	Storage          Check       `json:"storage"`
	StorageLocations *Check      `json:"storage_locations,omitempty"`
	MasterKey        *Check      `json:"master_key,omitempty"`
	Counts           *Counts     `json:"counts,omitempty"`
	Background       *Background `json:"background,omitempty"`
	Instances        []Instance  `json:"instances,omitzero"`
}

type Check struct {
	Healthy bool   `json:"healthy"`
	Reason  string `json:"reason,omitempty"`
}

type Counts struct {
	Organizations        int64 `json:"organizations"`
	Models               int64 `json:"models"`
	Uploads              int64 `json:"uploads"`
	PendingNotifications int64 `json:"pending_notifications"`
}

type Background struct {
	Jobs              Check `json:"jobs"`
	UploadSweep       Check `json:"upload_sweep"`
	NotificationPurge Check `json:"notification_purge"`
}

type Lateness struct {
	Jobs, FailingPurges, Uploads, Notifications int64
}

func (l Lateness) Background() Background {
	minutes := int(LateAfter.Minutes())
	return Background{
		Jobs: check(
			late(l.Jobs, "no services API is running jobs (jobs due for over %[2]d minutes: %[1]d)", minutes),
			late(l.FailingPurges, "check the storage the services API uses (file purges failing and retrying: %d)"),
		),
		UploadSweep:       check(late(l.Uploads, "the upload sweep is not running (unfinished uploads expired over %[2]d minutes ago: %[1]d)", minutes)),
		NotificationPurge: check(late(l.Notifications, "the notification purge is not running (kept notifications past %[2]d days: %[1]d)", int(subscription.KeptFor.Hours()/24))),
	}
}

func late(count int64, format string, args ...any) string {
	if count == 0 {
		return ""
	}
	return fmt.Sprintf(format, append([]any{count}, args...)...)
}

func check(reasons ...string) Check {
	reason := strings.Join(slices.DeleteFunc(reasons, func(r string) bool { return r == "" }), "; ")
	return Check{Healthy: reason == "", Reason: reason}
}

type Repository interface {
	SchemaVersion(ctx context.Context) (string, error)
	Counts(ctx context.Context) (Counts, error)
	Lateness(ctx context.Context, before time.Time) (Lateness, error)
	Instances(ctx context.Context, seenAfter time.Time) ([]Instance, error)
}
