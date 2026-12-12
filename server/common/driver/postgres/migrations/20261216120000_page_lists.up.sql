CREATE INDEX models_organization_id_id ON api.models (organization_id, id);
CREATE INDEX versions_model_id_id ON api.versions (model_id, id);
DROP INDEX api.versions_model_id;
CREATE INDEX service_accounts_organization_id_id ON admin.service_accounts (organization_id, id);
CREATE INDEX operators_created_at_fingerprint ON admin.operators (created_at, fingerprint);
