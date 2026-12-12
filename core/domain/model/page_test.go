package model

import (
	"errors"
	"testing"
	"uuid"
)

func TestAListPageWithAMalformedAfterOrLimitIsRefusedBeforeTheRepository(t *testing.T) {
	modelID := uuid.NewV7().String()
	tests := []struct {
		name  string
		after string
		limit int
	}{
		{"after not an ID", "not-an-id", 10},
		{"limit below 1", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, modelsErr := ListModels(t.Context(), nil, modelID, Tag{}, tt.after, tt.limit)
			_, versionsErr := ListVersions(t.Context(), nil, modelID, modelID, tt.after, tt.limit)

			if !errors.Is(modelsErr, ErrInvalidPage) || !errors.Is(versionsErr, ErrInvalidPage) {
				t.Fatalf("errors = %v and %v, want %v for both", modelsErr, versionsErr, ErrInvalidPage)
			}
		})
	}
}
