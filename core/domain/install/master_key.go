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
	return overall(instances, func(i Instance) (*Check, string) { return i.MasterKey, i.Process + ": " })
}

func overall(instances []Instance, verdictOf func(Instance) (verdict *Check, prefix string)) *Check {
	checked := false
	var reasons []string
	for _, i := range instances {
		verdict, prefix := verdictOf(i)
		if verdict == nil {
			continue
		}
		checked = true
		if reason := prefix + verdict.Reason; !verdict.Healthy && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	if !checked {
		return nil
	}
	return new(check(reasons...))
}

func tokenCheck(logger log.Logger, process string, masterKey model.Keys) func(context.Context) *Check {
	if masterKey == nil {
		return func(context.Context) *Check { return nil }
	}
	name := strings.ToUpper(process) + "_MASTER_KEY_TOKEN"
	warnedUnreadable, renewed := false, false
	return func(ctx context.Context) *Check {
		left, whole, err := masterKey.TokenLifetime(ctx)
		var renewErr error
		if err == nil && left > 0 && (!renewed || left < whole/10*9) {
			if renewErr = masterKey.RenewToken(ctx, max(left, whole)); renewErr == nil {
				renewed = true
				left, whole, err = masterKey.TokenLifetime(ctx)
			}
		}
		verdict := check(tokenTrouble(name, left, whole, err, renewErr))
		unreadable := errors.Is(err, model.ErrTokenLifetimeUnreadable)
		if verdict.Healthy || ctx.Err() != nil || unreadable && warnedUnreadable {
			return &verdict
		}
		warnedUnreadable = warnedUnreadable || unreadable
		telemetry.Warn(ctx, logger, "check the master key token", attribute.String("reason", verdict.Reason))
		return &verdict
	}
}

func tokenTrouble(name string, left, whole time.Duration, err, renewErr error) string {
	neverExpires := left == 0
	switch {
	case errors.Is(err, model.ErrTokenRefused):
		return name + " expired or was revoked: run kouadm compose bao configure <dir>, or replace it in your key service"
	case errors.Is(err, model.ErrTokenLifetimeUnreadable):
		return name + " works, but Kourou can neither read its lifetime nor renew it: it lacks the default policy or was issued in a namespace, so renew it in your key service"
	case err != nil:
		return name + " could not be checked: " + err.Error()
	case !neverExpires && left < whole/2:
		cause := "it reached its maximum lifetime, so replace it in your key service"
		if renewErr != nil {
			cause = renewErr.Error() + ": fix this, or replace the token in your key service"
		}
		return name + " expires on " + time.Now().Add(left).UTC().Format(time.DateOnly) + ", with less than half of its life left, and Kourou cannot renew it: " + cause
	}
	return ""
}
