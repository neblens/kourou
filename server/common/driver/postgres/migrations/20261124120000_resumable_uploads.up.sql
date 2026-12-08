ALTER TABLE organisations
  ADD COLUMN max_config_size bigint,
  ADD COLUMN max_weights_size bigint;

ALTER TABLE versions
  ADD COLUMN cancelled_at timestamptz,
  ADD COLUMN upload_expires_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE versions ALTER COLUMN upload_expires_at DROP DEFAULT;

CREATE INDEX versions_unfinished ON versions (upload_expires_at) WHERE cancelled_at IS NULL AND (config_size IS NULL OR weights_size IS NULL);

CREATE TABLE uploads (
  version_id uuid NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
  file text NOT NULL,
  size bigint NOT NULL,
  object uuid NOT NULL,
  storage_upload_id text NOT NULL,
  received bigint NOT NULL DEFAULT 0,
  hash_state bytea NOT NULL DEFAULT '',
  etags text[] NOT NULL DEFAULT '{}',
  PRIMARY KEY (version_id, file)
);
