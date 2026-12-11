ALTER TABLE admin.service_accounts
  ADD COLUMN previous_key_hash bytea UNIQUE,
  ADD COLUMN previous_key_expires_at timestamptz;

CREATE OR REPLACE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (id uuid, organization_id uuid, name text, created_at timestamptz, max_file_size bigint, storage_limit bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organization_id, s.name, s.created_at, o.max_file_size, o.storage_limit
  FROM admin.service_accounts s JOIN admin.organizations o ON o.id = s.organization_id
  WHERE (s.key_hash = $1 OR (s.previous_key_hash = $1 AND s.previous_key_expires_at > now())) AND s.withdrawn_at IS NULL
$$;
