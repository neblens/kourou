CREATE INDEX models_organisation_id_name ON models (organisation_id, name, created_at);

CREATE INDEX versions_model_id ON versions (model_id);

CREATE TABLE model_tags (
  model_id uuid NOT NULL REFERENCES models (id) ON DELETE CASCADE,
  key text NOT NULL,
  value text NOT NULL,
  PRIMARY KEY (model_id, key)
);
