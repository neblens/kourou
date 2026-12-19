CREATE TABLE api.idempotency_keys (
  organization_id uuid NOT NULL,
  key text NOT NULL,
  request text NOT NULL,
  model_id uuid NOT NULL REFERENCES api.models (id) ON DELETE CASCADE,
  version_id uuid REFERENCES api.versions (id) ON DELETE CASCADE,
  build_id uuid REFERENCES api.builds (id) ON DELETE CASCADE,
  PRIMARY KEY (organization_id, key)
);

CREATE INDEX idempotency_keys_model_id ON api.idempotency_keys (model_id);
CREATE INDEX idempotency_keys_version_id ON api.idempotency_keys (version_id);
CREATE INDEX idempotency_keys_build_id ON api.idempotency_keys (build_id);

GRANT SELECT, INSERT ON api.idempotency_keys TO kourou_api;
