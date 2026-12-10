DO $$
DECLARE
  r text;
BEGIN
  FOREACH r IN ARRAY ARRAY['kourou_admin', 'kourou_api', 'kourou_devices'] LOOP
    BEGIN
      IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = r) THEN
        EXECUTE format('CREATE ROLE %I NOLOGIN', r);
      END IF;
    EXCEPTION WHEN duplicate_object OR unique_violation THEN
      NULL;
    END;
  END LOOP;
END
$$;

ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

CREATE SCHEMA IF NOT EXISTS api;

CREATE TABLE admin.organisations (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  max_file_size bigint,
  created_at timestamptz NOT NULL DEFAULT now(),
  storage_limit bigint NOT NULL DEFAULT -1,
  download_limit bigint NOT NULL DEFAULT -1
);

CREATE TABLE admin.service_accounts (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL REFERENCES admin.organisations (id),
  name text NOT NULL,
  key_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now(),
  withdrawn_at timestamptz
);

INSERT INTO admin.organisations (id, name) VALUES (uuidv7(), 'default');

CREATE TABLE api.models (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  name text NOT NULL,
  slug text NOT NULL,
  builds jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX models_organisation_id_name ON api.models (organisation_id, name, created_at);
CREATE UNIQUE INDEX models_organisation_id_slug ON api.models (organisation_id, slug);

CREATE TABLE api.model_tags (
  model_id uuid NOT NULL REFERENCES api.models (id) ON DELETE CASCADE,
  key text NOT NULL,
  value text NOT NULL,
  PRIMARY KEY (model_id, key)
);

CREATE INDEX model_tags_key_value ON api.model_tags (key, value, model_id);

CREATE TABLE api.versions (
  id uuid PRIMARY KEY,
  model_id uuid NOT NULL REFERENCES api.models (id),
  name text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX versions_model_id ON api.versions (model_id, created_at);
CREATE UNIQUE INDEX versions_model_id_name ON api.versions (model_id, lower(name));

CREATE TABLE api.builds (
  id uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES api.versions (id) ON DELETE CASCADE,
  runtime text NOT NULL,
  quantization text NOT NULL,
  size bigint,
  sha256 text NOT NULL,
  object uuid,
  upload_expires_at timestamptz NOT NULL,
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX builds_version_id ON api.builds (version_id);
CREATE UNIQUE INDEX builds_version_id_runtime_quantization ON api.builds (version_id, runtime, quantization) WHERE cancelled_at IS NULL;
CREATE INDEX builds_unfinished ON api.builds (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;

CREATE TABLE api.uploads (
  id uuid PRIMARY KEY REFERENCES api.builds (id) ON DELETE CASCADE,
  size bigint NOT NULL,
  object uuid NOT NULL,
  storage_upload_id text NOT NULL,
  received bigint NOT NULL DEFAULT 0,
  hash_state bytea NOT NULL DEFAULT '',
  etags text[] NOT NULL DEFAULT '{}'
);

CREATE TABLE api.jobs (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  kind text NOT NULL,
  payload jsonb NOT NULL,
  attempts integer NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT '',
  claimed_until timestamptz
);

CREATE INDEX jobs_kind_run_after ON api.jobs (kind, run_after);
CREATE INDEX jobs_notify_upload_subscription ON api.jobs ((payload->>'subscription_id')) WHERE kind = 'notify-upload';
CREATE INDEX jobs_claimed_by_organisation ON api.jobs (organisation_id, kind) WHERE claimed_until IS NOT NULL;

CREATE TABLE api.tag_limits (
  organisation_id uuid NOT NULL,
  key text NOT NULL,
  value text NOT NULL,
  storage_limit bigint NOT NULL CHECK (storage_limit >= 0),
  PRIMARY KEY (organisation_id, key, value)
);

CREATE TABLE api.subscriptions (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL,
  url text NOT NULL,
  secret text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX subscriptions_organisation_id ON api.subscriptions (organisation_id);

CREATE TABLE api.download_usage (
  organisation_id uuid NOT NULL,
  month date NOT NULL,
  bytes bigint NOT NULL,
  PRIMARY KEY (organisation_id, month)
);

-- A build holds its stored size, its declared size while its upload is unexpired, then the bytes it received until the sweep cancels it.
CREATE VIEW api.build_usage AS
  SELECT b.version_id, coalesce(b.size, CASE WHEN b.upload_expires_at > now() THEN u.size ELSE u.received END, 0) AS used
  FROM api.builds b LEFT JOIN api.uploads u ON u.id = b.id;

CREATE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (id uuid, organisation_id uuid, name text, created_at timestamptz, max_file_size bigint, storage_limit bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organisation_id, s.name, s.created_at, o.max_file_size, o.storage_limit
  FROM admin.service_accounts s JOIN admin.organisations o ON o.id = s.organisation_id
  WHERE s.key_hash = $1 AND s.withdrawn_at IS NULL
$$;

CREATE FUNCTION admin.download_limit(organisation_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT o.download_limit FROM admin.organisations o WHERE o.id = $1
$$;

CREATE FUNCTION admin.service_account_active(id uuid)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT EXISTS (SELECT 1 FROM admin.service_accounts s WHERE s.id = $1 AND s.withdrawn_at IS NULL)
$$;

CREATE FUNCTION api.used_storage(organisation_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT coalesce(sum(s.used), 0)::bigint
  FROM api.build_usage s JOIN api.versions v ON v.id = s.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organisation_id = $1
$$;

CREATE FUNCTION api.downloaded_bytes(organisation_id uuid, month date)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT coalesce((SELECT d.bytes FROM api.download_usage d WHERE d.organisation_id = $1 AND d.month = $2), 0)
$$;

CREATE FUNCTION api.download_file(organisation_id uuid, model_id uuid, version_id uuid, build_id uuid)
RETURNS TABLE (id uuid, runtime text, quantization text, size bigint, sha256 text, created_at timestamptz, object text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT f.id, f.runtime, f.quantization, f.size, f.sha256, f.created_at, f.object::text
  FROM api.builds f JOIN api.versions v ON v.id = f.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organisation_id = $1 AND m.id = $2 AND v.id = $3 AND f.id = $4 AND f.size IS NOT NULL
$$;

CREATE FUNCTION api.add_downloaded_bytes(organisation_id uuid, month date, bytes bigint)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO api.download_usage AS d (organisation_id, month, bytes) VALUES ($1, $2, $3)
  ON CONFLICT (organisation_id, month) DO UPDATE SET bytes = d.bytes + EXCLUDED.bytes
$$;

GRANT USAGE ON SCHEMA admin TO kourou_admin, kourou_api, kourou_devices;
GRANT USAGE ON SCHEMA api TO kourou_api, kourou_admin, kourou_devices;
GRANT SELECT ON admin.schema_migrations TO kourou_admin, kourou_api, kourou_devices;
GRANT SELECT, INSERT, UPDATE, DELETE ON admin.organisations, admin.service_accounts TO kourou_admin;
GRANT SELECT, INSERT, UPDATE, DELETE ON api.models, api.model_tags, api.versions, api.builds, api.uploads, api.jobs, api.tag_limits TO kourou_api;
GRANT SELECT, INSERT, DELETE ON api.subscriptions TO kourou_api;
GRANT SELECT, INSERT, UPDATE ON api.download_usage TO kourou_api;
GRANT SELECT ON api.build_usage TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.authenticate(bytea) TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.download_limit(uuid) TO kourou_devices;
GRANT EXECUTE ON FUNCTION admin.service_account_active(uuid) TO kourou_api, kourou_devices;
GRANT EXECUTE ON FUNCTION api.used_storage(uuid) TO kourou_admin, kourou_api;
GRANT EXECUTE ON FUNCTION api.downloaded_bytes(uuid, date) TO kourou_admin, kourou_api, kourou_devices;
GRANT EXECUTE ON FUNCTION api.download_file(uuid, uuid, uuid, uuid), api.add_downloaded_bytes(uuid, date, bigint) TO kourou_devices;
