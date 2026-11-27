package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/driver/runner/docker"
	"github.com/neblens/kourou/driver/runner/local"
)

func TestRunnerBackendIsChosenByRunnerBackend(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  model.RunnerBackend
	}{
		{"unset", "", &docker.Engine{}},
		{"docker", "docker", &docker.Engine{}},
		{"local", "local", &local.Runner{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("RUNNER_BACKEND", tt.value)

			got, err := runnerBackend()

			if err != nil || reflect.TypeOf(got) != reflect.TypeOf(tt.want) {
				t.Fatalf("runnerBackend = %T (%v), want %T", got, err, tt.want)
			}
		})
	}
}

func TestUnknownRunnerBackendRefusesToStartNamingTheValues(t *testing.T) {
	t.Setenv("RUNNER_BACKEND", "kubernetes")

	_, err := runnerBackend()

	if err == nil || !strings.Contains(err.Error(), "docker") || !strings.Contains(err.Error(), "local") {
		t.Fatalf("runnerBackend = %v, want an error naming docker and local", err)
	}
}
