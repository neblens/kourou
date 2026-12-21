DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM api.subscriptions WHERE wrapped_secret IS NOT NULL) THEN
    RAISE EXCEPTION 'encrypted subscription secrets exist: delete those subscriptions before rolling back, since this rollback would make their secrets unreadable';
  END IF;
END $$;

REVOKE UPDATE (secret, wrapped_secret) ON api.subscriptions FROM kourou_api;
ALTER TABLE api.subscriptions DROP CONSTRAINT subscriptions_one_secret;
ALTER TABLE api.subscriptions DROP COLUMN wrapped_secret;
ALTER TABLE api.subscriptions ALTER COLUMN secret SET NOT NULL;
