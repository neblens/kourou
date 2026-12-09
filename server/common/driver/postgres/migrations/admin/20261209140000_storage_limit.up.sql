ALTER TABLE admin.organisations ADD COLUMN storage_limit bigint NOT NULL DEFAULT -1;

DROP FUNCTION admin.authenticate(bytea);

CREATE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (id uuid, organisation_id uuid, name text, created_at timestamptz, max_file_size bigint, storage_limit bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organisation_id, s.name, s.created_at, o.max_file_size, o.storage_limit
  FROM admin.service_accounts s JOIN admin.organisations o ON o.id = s.organisation_id
  WHERE s.key_hash = $1 AND s.withdrawn_at IS NULL
$$;

GRANT EXECUTE ON FUNCTION admin.authenticate(bytea) TO kourou_api;
