DROP FUNCTION admin.organization_rate_limits(uuid);

DROP FUNCTION admin.authenticate(bytea);

CREATE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (id uuid, organization_id uuid, name text, created_at timestamptz, max_file_size bigint, storage_limit bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organization_id, s.name, s.created_at, o.max_file_size, o.storage_limit
  FROM admin.service_accounts s JOIN admin.organizations o ON o.id = s.organization_id
  WHERE (s.key_hash = $1 OR (s.previous_key_hash = $1 AND s.previous_key_expires_at > now())) AND s.withdrawn_at IS NULL
$$;

GRANT EXECUTE ON FUNCTION admin.authenticate(bytea) TO kourou_api;

ALTER TABLE admin.organizations
  DROP COLUMN read_rate_requests,
  DROP COLUMN read_rate_period_seconds,
  DROP COLUMN write_rate_requests,
  DROP COLUMN write_rate_period_seconds,
  DROP COLUMN transfer_rate_requests,
  DROP COLUMN transfer_rate_period_seconds,
  DROP COLUMN link_rate_requests,
  DROP COLUMN link_rate_period_seconds,
  DROP COLUMN chunk_rate_requests,
  DROP COLUMN chunk_rate_period_seconds;
