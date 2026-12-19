package cmd

import (
	"context"
	"errors"
	"time"
)

func createSubscription(ctx context.Context, s session, args []string) error {
	created, err := s.client.CreateSubscription(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(created, func() error { return writeNewSubscription(s.stdout, created) })
}

func listSubscriptions(ctx context.Context, s session, _ []string) error {
	list, err := s.client.ListSubscriptions(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeSubscriptions(s.stdout, list...) })
}

func deleteSubscription(ctx context.Context, s session, args []string) error {
	return s.client.DeleteSubscription(ctx, args[0])
}

func replayNotifications(ctx context.Context, s session, args []string) error {
	replayed, err := s.client.ReplayNotifications(ctx, args[0], s.since)
	if err != nil {
		return err
	}
	return s.show(replayed, func() error { return writeReplayed(s.stdout, replayed) })
}

func parseSince(s *session) func(string) error {
	return func(flag string) error {
		if at, err := time.Parse(time.RFC3339, flag); err == nil {
			s.since = at
			return nil
		}
		ago, err := time.ParseDuration(flag)
		if err != nil {
			return errors.New("want an RFC 3339 instant or a duration such as 24h")
		}
		s.since = time.Now().Add(-ago)
		return nil
	}
}

func showNotifications(ctx context.Context, s session, _ []string) error {
	settings, err := s.client.NotificationSettings(ctx)
	if err != nil {
		return err
	}
	return s.show(settings, func() error { return writeNotificationSettings(s.stdout, settings) })
}

func setNotificationRetries(ctx context.Context, s session, _ []string) error {
	settings, err := s.client.SetNotificationRetries(ctx, s.retries)
	if err != nil {
		return err
	}
	return s.show(settings, func() error { return writeNotificationSettings(s.stdout, settings) })
}
