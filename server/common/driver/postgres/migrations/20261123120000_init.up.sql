CREATE TABLE organisations (
  id uuid PRIMARY KEY,
  name text NOT NULL,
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

CREATE TABLE versions (
  id uuid PRIMARY KEY,
  model_id uuid NOT NULL REFERENCES models (id),
  name text NOT NULL,
  config_size bigint,
  config_sha256 text NOT NULL,
  config_object uuid,
  weights_size bigint,
  weights_sha256 text NOT NULL,
  weights_object uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
