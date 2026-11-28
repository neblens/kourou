package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const defaultQuantization = "fp32"

var (
	runtimes      = []string{"onnxruntime", "litert", "executorch"}
	quantizations = []string{defaultQuantization, "fp16", "int8", "int4"}

	ErrInvalidProfile = errors.New("invalid profile")
	ErrProfileExists  = errors.New("the model already has a profile for this runtime and quantization")

	errUnsupportedRuntime      = fmt.Errorf("%w: runtime must be one of %s", ErrInvalidProfile, strings.Join(runtimes, ", "))
	errUnsupportedQuantization = fmt.Errorf("%w: quantization must be one of %s", ErrInvalidProfile, strings.Join(quantizations, ", "))
)

type Profile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Runtime      string    `json:"runtime"`
	Quantization string    `json:"quantization"`
	CreatedAt    time.Time `json:"created_at"`
}

func CreateProfile(ctx context.Context, repo Repository, organisationID, modelID string, p Profile) (Profile, error) {
	if !validID(modelID) {
		return Profile{}, ErrNotFound
	}
	if p.Quantization == "" {
		p.Quantization = defaultQuantization
	}
	if !slices.Contains(runtimes, p.Runtime) {
		return Profile{}, errUnsupportedRuntime
	}
	if !slices.Contains(quantizations, p.Quantization) {
		return Profile{}, errUnsupportedQuantization
	}
	return repo.CreateProfile(ctx, organisationID, modelID, p)
}

func ListProfiles(ctx context.Context, repo Repository, organisationID, modelID string) ([]Profile, error) {
	if !validID(modelID) {
		return nil, ErrNotFound
	}
	return repo.ListProfiles(ctx, organisationID, modelID)
}

func DeleteProfile(ctx context.Context, repo Repository, organisationID, modelID, profileID string) error {
	if !validID(modelID) || !validID(profileID) {
		return ErrNotFound
	}
	return repo.DeleteProfile(ctx, organisationID, modelID, profileID)
}
