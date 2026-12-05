package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/runner/docker"
	"github.com/neblens/kourou/server/common/driver/runner/local"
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

			got, err := runnerBackend("image", "script.py")

			if err != nil || reflect.TypeOf(got) != reflect.TypeOf(tt.want) {
				t.Fatalf("runnerBackend = %T (%v), want %T", got, err, tt.want)
			}
		})
	}
}

func TestUnknownRunnerBackendRefusesToStartNamingTheValues(t *testing.T) {
	t.Setenv("RUNNER_BACKEND", "kubernetes")

	_, err := runnerBackend("image", "script.py")

	if err == nil || !strings.Contains(err.Error(), "docker") || !strings.Contains(err.Error(), "local") {
		t.Fatalf("runnerBackend = %v, want an error naming docker and local", err)
	}
}

func TestCheckAndExportJobsEachGetTheirOwnScriptOnTheLocalBackend(t *testing.T) {
	t.Setenv("RUNNER_BACKEND", "local")
	t.Setenv("JOBS_DIR", "jobs")
	t.Setenv("CHECK_SCRIPT", "check.py")
	t.Setenv("EXPORT_SCRIPT", "export.py")

	check, export, err := runners()

	if want := local.New("check.py", "jobs"); err != nil || !reflect.DeepEqual(check, want) {
		t.Fatalf("check runner = %+v (%v), want %+v", check, err, want)
	}
	if want := local.New("export.py", "jobs"); !reflect.DeepEqual(export, want) {
		t.Fatalf("export runner = %+v, want %+v", export, want)
	}
}
