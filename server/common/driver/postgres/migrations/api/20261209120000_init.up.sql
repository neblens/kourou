DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_api') THEN
    CREATE ROLE kourou_api NOLOGIN;
  END IF;
END
$$;

ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

CREATE TABLE api.models (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  name text NOT NULL,
  builds jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX models_organisation_id_name ON api.models (organisation_id, name, created_at);

CREATE TABLE api.model_tags (
  model_id uuid NOT NULL REFERENCES api.models (id) ON DELETE CASCADE,
  key text NOT NULL,
  value text NOT NULL,
  PRIMARY KEY (model_id, key)
);

CREATE TABLE api.versions (
  id uuid PRIMARY KEY,
  model_id uuid NOT NULL REFERENCES api.models (id),
  name text NOT NULL,
  size bigint,
  sha256 text NOT NULL,
  object uuid,
  upload_expires_at timestamptz NOT NULL,
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX versions_model_id ON api.versions (model_id);
CREATE INDEX versions_unfinished ON api.versions (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;

CREATE TABLE api.builds (
  id uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES api.versions (id) ON DELETE CASCADE,
  runtime text NOT NULL,
  quantization text NOT NULL,
  size bigint,
  sha256 text NOT NULL,
  object uuid,
  upload_expires_at timestamptz NOT NULL,
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX builds_version_id ON api.builds (version_id);
CREATE UNIQUE INDEX builds_version_id_runtime_quantization ON api.builds (version_id, runtime, quantization) WHERE cancelled_at IS NULL;
CREATE INDEX builds_unfinished ON api.builds (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;

CREATE TABLE api.uploads (
  id uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES api.versions (id) ON DELETE CASCADE,
  build_id uuid REFERENCES api.builds (id) ON DELETE CASCADE,
  size bigint NOT NULL,
  object uuid NOT NULL,
  storage_upload_id text NOT NULL,
  received bigint NOT NULL DEFAULT 0,
  hash_state bytea NOT NULL DEFAULT '',
  etags text[] NOT NULL DEFAULT '{}',
  CONSTRAINT uploads_file CHECK (id = coalesce(build_id, version_id))
);

CREATE INDEX uploads_version_id ON api.uploads (version_id);
CREATE INDEX uploads_build_id ON api.uploads (build_id) WHERE build_id IS NOT NULL;

CREATE TABLE api.jobs (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  kind text NOT NULL,
  payload jsonb NOT NULL,
  attempts integer NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT ''
);

CREATE INDEX jobs_kind_run_after ON api.jobs (kind, run_after);

GRANT USAGE ON SCHEMA api TO kourou_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON api.models, api.model_tags, api.versions, api.builds, api.uploads, api.jobs TO kourou_api;
GRANT SELECT ON api.schema_migrations TO kourou_api;
