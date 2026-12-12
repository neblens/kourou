DROP INDEX admin.operators_created_at_fingerprint;
DROP INDEX admin.service_accounts_organization_id_id;
CREATE INDEX versions_model_id ON api.versions (model_id, created_at);
DROP INDEX api.versions_model_id_id;
DROP INDEX api.models_organization_id_id;
