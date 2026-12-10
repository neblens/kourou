CREATE TABLE api.subscriptions (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  url text NOT NULL,
  secret text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX subscriptions_organisation_id ON api.subscriptions (organisation_id);

GRANT SELECT, INSERT, DELETE ON api.subscriptions TO kourou_api;

CREATE INDEX jobs_notify_upload_subscription ON api.jobs ((payload->>'subscription_id')) WHERE kind = 'notify-upload';

ALTER TABLE api.jobs ADD COLUMN claimed_until timestamptz;

CREATE INDEX jobs_claimed_by_organisation ON api.jobs (organisation_id, kind) WHERE claimed_until IS NOT NULL;
