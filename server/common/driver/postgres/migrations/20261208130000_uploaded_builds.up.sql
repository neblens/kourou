CREATE TABLE builds (
  id uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
  runtime text NOT NULL,
  quantization text NOT NULL,
  size bigint,
  sha256 text NOT NULL,
  object uuid,
  upload_expires_at timestamptz NOT NULL,
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX builds_version_id ON builds (version_id);
CREATE UNIQUE INDEX builds_version_id_runtime_quantization ON builds (version_id, runtime, quantization) WHERE cancelled_at IS NULL;
CREATE INDEX builds_unfinished ON builds (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;
ALTER TABLE uploads DROP CONSTRAINT uploads_pkey;
ALTER TABLE uploads ADD COLUMN id uuid;
UPDATE uploads SET id = version_id;
ALTER TABLE uploads ALTER COLUMN id SET NOT NULL;
ALTER TABLE uploads ADD PRIMARY KEY (id);
ALTER TABLE uploads ADD COLUMN build_id uuid REFERENCES builds (id) ON DELETE CASCADE;
ALTER TABLE uploads ADD CONSTRAINT uploads_file CHECK (id = coalesce(build_id, version_id));
CREATE INDEX uploads_version_id ON uploads (version_id);
CREATE INDEX uploads_build_id ON uploads (build_id) WHERE build_id IS NOT NULL;
