ALTER TABLE api.subscriptions ADD COLUMN wrapped_secret text;
ALTER TABLE api.subscriptions ALTER COLUMN secret DROP NOT NULL;
ALTER TABLE api.subscriptions ADD CONSTRAINT subscriptions_one_secret CHECK ((secret IS NULL) <> (wrapped_secret IS NULL));

GRANT UPDATE (secret, wrapped_secret) ON api.subscriptions TO kourou_api;
