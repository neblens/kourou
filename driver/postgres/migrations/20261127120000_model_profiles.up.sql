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
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (version_id, runtime, quantization)
);

CREATE INDEX builds_profile_id ON builds (profile_id);
