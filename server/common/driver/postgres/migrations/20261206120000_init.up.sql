CREATE TABLE organisations (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  max_archive_size bigint,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE service_accounts (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL REFERENCES organisations (id),
  name text NOT NULL,
  key_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now(),
  withdrawn_at timestamptz
);

CREATE TABLE models (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL REFERENCES organisations (id),
  name text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX models_organisation_id_name ON models (organisation_id, name, created_at);

CREATE TABLE model_tags (
  model_id uuid NOT NULL REFERENCES models (id) ON DELETE CASCADE,
  key text NOT NULL,
  value text NOT NULL,
  PRIMARY KEY (model_id, key)
);

CREATE TABLE versions (
  id uuid PRIMARY KEY,
  model_id uuid NOT NULL REFERENCES models (id),
  name text NOT NULL,
  size bigint,
  sha256 text NOT NULL,
  object uuid,
  check_state text NOT NULL DEFAULT 'pending' CHECK (check_state IN ('pending', 'accepted', 'refused')),
  check_reason text NOT NULL DEFAULT '',
  upload_expires_at timestamptz NOT NULL,
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX versions_model_id ON versions (model_id);

CREATE INDEX versions_unfinished ON versions (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;

CREATE TABLE uploads (
  version_id uuid PRIMARY KEY REFERENCES versions (id) ON DELETE CASCADE,
  size bigint NOT NULL,
  object uuid NOT NULL,
  storage_upload_id text NOT NULL,
  received bigint NOT NULL DEFAULT 0,
  hash_state bytea NOT NULL DEFAULT '',
  etags text[] NOT NULL DEFAULT '{}'
);

CREATE TABLE jobs (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL REFERENCES organisations (id),
  kind text NOT NULL,
  payload jsonb NOT NULL,
  attempts integer NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT ''
);

CREATE INDEX jobs_kind_run_after ON jobs (kind, run_after);

CREATE TABLE profiles (
  id uuid PRIMARY KEY,
  model_id uuid NOT NULL REFERENCES models (id) ON DELETE CASCADE,
  name text NOT NULL,
  runtime text NOT NULL,
  quantization text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (model_id, runtime, quantization)
);

CREATE TABLE builds (
  id uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
  profile_id uuid REFERENCES profiles (id) ON DELETE SET NULL,
  runtime text NOT NULL,
  quantization text NOT NULL,
  state text NOT NULL,
  size bigint,
  sha256 text,
  object uuid,
  failure_reason text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (version_id, runtime, quantization),
  CONSTRAINT builds_state CHECK (state IN ('pending', 'ready', 'failed')),
  CONSTRAINT builds_file CHECK (num_nulls(size, sha256, object) = CASE WHEN state = 'ready' THEN 0 ELSE 3 END),
  CONSTRAINT builds_failure_reason CHECK ((state = 'failed') = (failure_reason <> ''))
);

CREATE INDEX builds_profile_id ON builds (profile_id);

INSERT INTO organisations (id, name) VALUES (uuidv7(), 'default');
