DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_admin') THEN
    CREATE ROLE kourou_admin NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_api') THEN
    CREATE ROLE kourou_api NOLOGIN;
  END IF;
END
$$;

ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

CREATE TABLE admin.organisations (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  max_archive_size bigint,
  created_at timestamptz NOT NULL DEFAULT now()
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

GRANT USAGE ON SCHEMA admin TO kourou_admin, kourou_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON admin.organisations, admin.service_accounts TO kourou_admin;
GRANT SELECT ON admin.schema_migrations TO kourou_admin;

-- The API's only way into this schema: change it by adding a new function, never in place, so either side upgrades alone.
CREATE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (id uuid, organisation_id uuid, name text, created_at timestamptz, max_archive_size bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organisation_id, s.name, s.created_at, o.max_archive_size
  FROM admin.service_accounts s JOIN admin.organisations o ON o.id = s.organisation_id
  WHERE s.key_hash = $1 AND s.withdrawn_at IS NULL
$$;

GRANT EXECUTE ON FUNCTION admin.authenticate(bytea) TO kourou_api;
