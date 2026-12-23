package install

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/telemetry"
)

type LocationFailure struct {
	ID, Name string
	Err      error
}

type LocationCheck func(ctx context.Context) ([]LocationFailure, error)

func LocationsOf(instances []Instance) *Check {
	return overall(instances, func(i Instance) (*Check, string) { return i.Locations, "" })
}

func locationsVerdict(ctx context.Context, logger log.Logger, failures LocationCheck) *Check {
	failed, err := failures(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		telemetry.Warn(ctx, logger, "list the storage locations to check", telemetry.ErrorAttr(err))
		return new(check("the services API could not list the storage locations, see its log"))
	}
	reasons := make([]string, len(failed))
	for i, f := range failed {
		telemetry.Warn(ctx, logger, "storage location unusable", attribute.String("id", f.ID), attribute.String("name", f.Name), telemetry.ErrorAttr(f.Err))
		// a location's name can identify a client, so the diagnostic only shows its ID
		reasons[i] = "the services API cannot use storage location " + f.ID + ", see its log"
	}
	return new(check(reasons...))
}
