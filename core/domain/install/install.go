package install

import "context"

type Diagnostic struct {
	Version  string  `json:"version"`
	Schema   string  `json:"schema"`
	Database Check   `json:"database"`
	Counts   *Counts `json:"counts,omitempty"`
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

type Repository interface {
	SchemaVersion(ctx context.Context) (string, error)
	Counts(ctx context.Context) (Counts, error)
}
