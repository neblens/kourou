package subscription

import (
	"context"
	"fmt"

	"github.com/neblens/kourou/core/domain/model"
)

func EncryptSecrets(ctx context.Context, repo Repository, keys model.Keys) error {
	if keys == nil {
		return nil
	}
	plaintext, err := repo.PlaintextSecrets(ctx)
	if err != nil {
		return err
	}
	for _, s := range plaintext {
		wrapped, err := keys.Wrap(ctx, []byte(s.Secret))
		if err != nil {
			return fmt.Errorf("subscription %s: %w", s.ID, err)
		}
		if err := repo.SetWrappedSecret(ctx, s.ID, s.Secret, wrapped); err != nil {
			return err
		}
	}
	return nil
}

func unwrapSecret(ctx context.Context, keys model.Keys, s Subscription) (Subscription, error) {
	if s.WrappedSecret == "" {
		return s, nil
	}
	secret, err := model.Unwrap(ctx, keys, s.WrappedSecret)
	if err != nil {
		return Subscription{}, fmt.Errorf("unwrap subscription secret: %w", err)
	}
	s.Secret, s.WrappedSecret = string(secret), ""
	return s, nil
}
