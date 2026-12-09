CREATE TABLE api.tag_limits (
  organisation_id uuid NOT NULL,
  key text NOT NULL,
  value text NOT NULL,
  storage_limit bigint NOT NULL CHECK (storage_limit >= 0),
  PRIMARY KEY (organisation_id, key, value)
);

CREATE INDEX model_tags_key_value ON api.model_tags (key, value, model_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON api.tag_limits TO kourou_api;
