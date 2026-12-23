package model

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/neblens/kourou/core/domain/job"
)

type failingRemovals struct {
	Storage
	err     error
	removed []string
}

func (s *failingRemovals) Delete(_ context.Context, keys ...string) error {
	s.removed = append(s.removed, keys...)
	return s.err
}

func TestAPurgeStopsAtTheFirstFileOnlyWhenTheStorageDoesNotAnswer(t *testing.T) {
	files, err := json.Marshal([]Abandoned{{VersionID: "v", Object: "a"}, {VersionID: "v", Object: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	first, second := objectKey("org", "v", "a"), objectKey("org", "v", "b")
	for _, tt := range []struct {
		name string
		err  error
		want []string
	}{
		{"no answer", ErrNoAnswer, []string{first}},
		{"refused", errors.New("access denied"), []string{first, second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			storage := &failingRemovals{err: tt.err}
			purge := PurgeFiles(func(context.Context, string) (Storage, error) { return storage, nil })

			err := purge(context.Background(), job.Job{OrganizationID: "org", Payload: files})

			if !errors.Is(err, tt.err) || errors.Is(err, job.ErrGaveUp) || !reflect.DeepEqual(storage.removed, tt.want) {
				t.Fatalf("purge = %v after trying %q, want a retried failure after %q", err, storage.removed, tt.want)
			}
		})
	}
}
