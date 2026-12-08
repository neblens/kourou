ALTER TABLE versions ADD COLUMN check_state text NOT NULL DEFAULT 'pending' CHECK (check_state IN ('pending', 'accepted', 'refused')), ADD COLUMN check_reason text NOT NULL DEFAULT '';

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

INSERT INTO jobs (id, organisation_id, kind, payload)
SELECT uuidv7(), m.organisation_id, 'check-model', jsonb_build_object('version_id', v.id)
FROM versions v JOIN models m ON m.id = v.model_id
WHERE v.size IS NOT NULL;
