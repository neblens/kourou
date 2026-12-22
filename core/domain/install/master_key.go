package install

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/telemetry"
)

func MasterKeyOf(instances []Instance) *Check {
	checked := slices.DeleteFunc(slices.Clone(instances), func(i Instance) bool { return i.MasterKey == nil })
	if len(checked) == 0 {
		return nil
	}
	var reasons []string
	for _, i := range checked {
		reason := i.Process + ": " + i.MasterKey.Reason
		if !i.MasterKey.Healthy && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	verdict := check(reasons...)
	return &verdict
}

func tokenCheck(logger log.Logger, process string, masterKey model.Keys) func(context.Context) *Check {
	if masterKey == nil {
		return func(context.Context) *Check { return nil }
	}
	name := strings.ToUpper(process) + "_MASTER_KEY_TOKEN"
	warnedUnreadable := false
	return func(ctx context.Context) *Check {
		left, whole, err := masterKey.TokenLifetime(ctx)
		verdict := check(tokenTrouble(name, left, whole, err))
		unreadable := errors.Is(err, model.ErrTokenLifetimeUnreadable)
		if verdict.Healthy || ctx.Err() != nil || unreadable && warnedUnreadable {
			return &verdict
		}
		warnedUnreadable = warnedUnreadable || unreadable
		telemetry.Warn(ctx, logger, "check the master key token", attribute.String("reason", verdict.Reason))
		return &verdict
	}
}

func tokenTrouble(name string, left, whole time.Duration, err error) string {
	neverExpires := left == 0
	switch {
	case errors.Is(err, model.ErrTokenRefused):
		return name + " expired or was revoked: run kouadm compose bao configure <dir>, or replace it in your key service"
	case errors.Is(err, model.ErrTokenLifetimeUnreadable):
		return name + " works, but Kourou cannot read its lifetime: it lacks the default policy or was issued in a namespace, so watch its expiry in your key service"
	case err != nil:
		return name + " could not be checked: " + err.Error()
	case !neverExpires && left < whole/2:
		return name + " expires on " + time.Now().Add(left).UTC().Format(time.DateOnly) + ", with less than half of its life left: run kouadm compose bao renew <dir>, or renew it in your key service"
	}
	return ""
}
