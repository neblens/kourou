package subscription

import (
	"encoding/json"
	"time"
	"uuid"
)

const (
	KindNotifyUpload        = "notify-upload"
	typeBuildStored         = "build.stored"
	MaxPendingNotifications = 100
)

type Notification struct {
	SubscriptionID string          `json:"subscription_id"`
	Event          json.RawMessage `json:"event"`
}

type Event struct {
	ID        string      `json:"id"`
	Type      string      `json:"type"`
	CreatedAt time.Time   `json:"created_at"`
	Model     Named       `json:"model"`
	Version   Named       `json:"version"`
	Build     StoredBuild `json:"build"`
	Storage   Storage     `json:"storage"`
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
	ComputedAt       time.Time      `json:"computed_at"`
	ModelUsedStorage int64          `json:"model_used_storage"`
	Versions         []VersionUsage `json:"versions"`
	Tags             []TagUsage     `json:"tags"`
}

type VersionUsage struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	UsedStorage int64   `json:"used_storage"`
	Builds      []Build `json:"builds"`
}

type TagUsage struct {
	Key          string `json:"key"`
	Value        string `json:"value"`
	UsedStorage  int64  `json:"used_storage"`
	StorageLimit int64  `json:"storage_limit"`
}

func BuildStored(m, v Named, b StoredBuild, versions []VersionUsage, tags []TagUsage, at time.Time) Event {
	s := Storage{ComputedAt: at, Versions: versions, Tags: tags}
	for _, version := range versions {
		s.ModelUsedStorage += version.UsedStorage
	}
	return Event{ID: uuid.NewV7().String(), Type: typeBuildStored, CreatedAt: at, Model: m, Version: v, Build: b, Storage: s}
}
