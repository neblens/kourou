package subscription

import (
	"encoding/json"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	KindNotifyUpload   = "notify-upload"
	TypeBuildStored    = "build.stored"
	TypeBuildDeleted   = "build.deleted"
	TypeVersionDeleted = "version.deleted"
	TypeModelDeleted   = "model.deleted"
	TypeUploadCanceled = "upload.canceled"
	ReasonCanceled     = "canceled"
	ReasonExpired      = "expired"
	MaxEventVersions   = 100
	MinRetries         = 11
	MaxRetries         = 16
	DefaultRetries     = 14
	KeptFor            = 30 * 24 * time.Hour
)

type Notification struct {
	SubscriptionID string            `json:"subscription_id"`
	Event          json.RawMessage   `json:"event"`
	DeletedTags    map[string]string `json:"deleted_tags,omitempty"`
	Retries        int               `json:"retries,omitempty"`
}

type Replayed struct {
	Queued     int       `json:"queued"`
	ResumeFrom time.Time `json:"resume_from,omitzero"`
}

type Event struct {
	ID        string      `json:"id"`
	Type      string      `json:"type"`
	CreatedAt time.Time   `json:"created_at"`
	Model     Named       `json:"model"`
	Version   Named       `json:"version,omitzero"`
	Build     StoredBuild `json:"build,omitzero"`
	Reason    string      `json:"reason,omitempty"`
	Storage   Storage     `json:"storage,omitzero"`
}

type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Build struct {
	ID           string `json:"id"`
	Runtime      string `json:"runtime"`
	Quantization string `json:"quantization"`
	Size         int64  `json:"size"`
}

type StoredBuild struct {
	Build
	SHA256 string `json:"sha256"`
}

type Storage struct {
	ComputedAt       time.Time        `json:"computed_at"`
	ModelUsedStorage int64            `json:"model_used_storage"`
	Versions         []VersionUsage   `json:"versions"`
	Tags             []model.TagTotal `json:"tags"`
}

type VersionUsage struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	UsedStorage int64   `json:"used_storage"`
	Builds      []Build `json:"builds"`
}
