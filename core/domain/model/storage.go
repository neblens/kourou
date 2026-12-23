package model

import (
	"context"
	"fmt"

	"github.com/neblens/kourou/core/domain/organization"
)

type OrganizationStorage struct {
	UsedStorage      int64  `json:"used_storage"`
	StorageLimit     int64  `json:"storage_limit"`
	RemainingStorage int64  `json:"remaining_storage"`
	Location         string `json:"location"`
	Region           string `json:"region"`
}

type StorageLocation struct{ Name, Region string }

func ReadStorage(ctx context.Context, repo Repository, organizationID string, limit int64, defaultRegion string) (OrganizationStorage, error) {
	used, err := repo.UsedStorage(ctx, organizationID)
	if err != nil {
		return OrganizationStorage{}, err
	}
	l, err := repo.StorageLocation(ctx, organizationID)
	if err != nil {
		return OrganizationStorage{}, err
	}
	if l.Name == DefaultLocation {
		l.Region = defaultRegion
	}
	return OrganizationStorage{UsedStorage: used, StorageLimit: limit, RemainingStorage: remaining(limit, used), Location: l.Name, Region: l.Region}, nil
}

func checkFreeStorage(ctx context.Context, repo Repository, organizationID string, limit, size int64) error {
	if limit == organization.Unlimited {
		return nil
	}
	used, err := repo.UsedStorage(ctx, organizationID)
	if err != nil {
		return err
	}
	return CheckStorage(limit, used, size)
}

func CheckStorage(limit, used, size int64) error {
	return checkLimit("", limit, used, size)
}

func CheckTagStorage(t Tag, limit, used, size int64) error {
	return checkLimit("tag "+t.Key+"="+t.Value+" has a ", limit, used, size)
}

func checkLimit(subject string, limit, used, size int64) error {
	if limit == organization.Unlimited || size <= limit-used {
		return nil
	}
	return fmt.Errorf("%w: %sstorage limit of %d bytes, %d left", ErrStorageLimit, subject, limit, remaining(limit, used))
}

func remaining(limit, used int64) int64 {
	if limit == organization.Unlimited {
		return limit
	}
	return max(limit-used, 0)
}
