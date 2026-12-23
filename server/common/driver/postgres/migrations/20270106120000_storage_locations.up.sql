CREATE TABLE admin.storage_locations (
  id uuid PRIMARY KEY,
  name text NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,62}$' AND name <> 'default'),
  endpoint text NOT NULL,
  region text NOT NULL,
  bucket text NOT NULL,
  api_credentials text,
  api_wrapped_credentials text,
  devices_credentials text,
  devices_wrapped_credentials text,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT storage_locations_one_api_credentials CHECK ((api_credentials IS NULL) <> (api_wrapped_credentials IS NULL)),
  CONSTRAINT storage_locations_one_devices_credentials CHECK ((devices_credentials IS NULL) <> (devices_wrapped_credentials IS NULL))
);

GRANT INSERT, DELETE,
  SELECT (id, name, endpoint, region, bucket, created_at),
  UPDATE (api_credentials, api_wrapped_credentials, devices_credentials, devices_wrapped_credentials)
  ON admin.storage_locations TO kourou_admin;
