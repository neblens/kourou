package cmd

import "context"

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
