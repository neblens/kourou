package install

import (
	"reflect"
	"testing"
)

func TestEachLateCountFailsItsBackgroundCheckWithItsReason(t *testing.T) {
	healthy := Check{Healthy: true}
	cases := []struct {
		name     string
		lateness Lateness
		want     Background
	}{
		{"nothing late", Lateness{}, Background{Jobs: healthy, UploadSweep: healthy, NotificationPurge: healthy}},
		{"jobs due", Lateness{Jobs: 3}, Background{
			Jobs:        Check{Reason: "no services API is running jobs (jobs due for over 30 minutes: 3)"},
			UploadSweep: healthy, NotificationPurge: healthy,
		}},
		{"failing purges", Lateness{FailingPurges: 2}, Background{
			Jobs:        Check{Reason: "check the storage the services API uses (file purges failing and retrying: 2)"},
			UploadSweep: healthy, NotificationPurge: healthy,
		}},
		{"jobs due and failing purges", Lateness{Jobs: 3, FailingPurges: 2}, Background{
			Jobs:        Check{Reason: "no services API is running jobs (jobs due for over 30 minutes: 3); check the storage the services API uses (file purges failing and retrying: 2)"},
			UploadSweep: healthy, NotificationPurge: healthy,
		}},
		{"expired uploads", Lateness{Uploads: 4}, Background{
			Jobs:              healthy,
			UploadSweep:       Check{Reason: "the upload sweep is not running (unfinished uploads expired over 30 minutes ago: 4)"},
			NotificationPurge: healthy,
		}},
		{"old notifications", Lateness{Notifications: 5}, Background{
			Jobs: healthy, UploadSweep: healthy,
			NotificationPurge: Check{Reason: "the notification purge is not running (kept notifications past 30 days: 5)"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.lateness.Background(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("background = %+v, want %+v", got, c.want)
			}
		})
	}
}
