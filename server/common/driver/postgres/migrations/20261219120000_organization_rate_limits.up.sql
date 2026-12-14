ALTER TABLE admin.organizations
  ADD COLUMN read_rate_requests integer,
  ADD COLUMN read_rate_period_seconds integer,
  ADD COLUMN write_rate_requests integer,
  ADD COLUMN write_rate_period_seconds integer,
  ADD COLUMN transfer_rate_requests integer,
  ADD COLUMN transfer_rate_period_seconds integer,
  ADD COLUMN link_rate_requests integer,
  ADD COLUMN link_rate_period_seconds integer,
  ADD COLUMN chunk_rate_requests integer,
  ADD COLUMN chunk_rate_period_seconds integer,
  ADD CHECK ((read_rate_requests IS NULL) = (read_rate_period_seconds IS NULL)),
  ADD CHECK (read_rate_requests > 0 AND read_rate_period_seconds > 0),
  ADD CHECK ((write_rate_requests IS NULL) = (write_rate_period_seconds IS NULL)),
  ADD CHECK (write_rate_requests > 0 AND write_rate_period_seconds > 0),
  ADD CHECK ((transfer_rate_requests IS NULL) = (transfer_rate_period_seconds IS NULL)),
  ADD CHECK (transfer_rate_requests > 0 AND transfer_rate_period_seconds > 0),
  ADD CHECK ((link_rate_requests IS NULL) = (link_rate_period_seconds IS NULL)),
  ADD CHECK (link_rate_requests > 0 AND link_rate_period_seconds > 0),
  ADD CHECK ((chunk_rate_requests IS NULL) = (chunk_rate_period_seconds IS NULL)),
  ADD CHECK (chunk_rate_requests > 0 AND chunk_rate_period_seconds > 0);

DROP FUNCTION admin.authenticate(bytea);

CREATE FUNCTION admin.authenticate(key_hash bytea)
RETURNS TABLE (
  id uuid, organization_id uuid, name text, created_at timestamptz, max_file_size bigint, storage_limit bigint,
  read_rate_requests integer, read_rate_period_seconds integer,
  write_rate_requests integer, write_rate_period_seconds integer,
  transfer_rate_requests integer, transfer_rate_period_seconds integer,
  link_rate_requests integer, link_rate_period_seconds integer,
  chunk_rate_requests integer, chunk_rate_period_seconds integer
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT s.id, s.organization_id, s.name, s.created_at, o.max_file_size, o.storage_limit,
    o.read_rate_requests, o.read_rate_period_seconds,
    o.write_rate_requests, o.write_rate_period_seconds,
    o.transfer_rate_requests, o.transfer_rate_period_seconds,
    o.link_rate_requests, o.link_rate_period_seconds,
    o.chunk_rate_requests, o.chunk_rate_period_seconds
  FROM admin.service_accounts s JOIN admin.organizations o ON o.id = s.organization_id
  WHERE (s.key_hash = $1 OR (s.previous_key_hash = $1 AND s.previous_key_expires_at > now())) AND s.withdrawn_at IS NULL
$$;

CREATE FUNCTION admin.organization_rate_limits(organization_id uuid)
RETURNS TABLE (
  read_rate_requests integer, read_rate_period_seconds integer,
  write_rate_requests integer, write_rate_period_seconds integer,
  transfer_rate_requests integer, transfer_rate_period_seconds integer,
  link_rate_requests integer, link_rate_period_seconds integer,
  chunk_rate_requests integer, chunk_rate_period_seconds integer
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT o.read_rate_requests, o.read_rate_period_seconds,
    o.write_rate_requests, o.write_rate_period_seconds,
    o.transfer_rate_requests, o.transfer_rate_period_seconds,
    o.link_rate_requests, o.link_rate_period_seconds,
    o.chunk_rate_requests, o.chunk_rate_period_seconds
  FROM admin.organizations o WHERE o.id = $1
$$;

GRANT EXECUTE ON FUNCTION admin.authenticate(bytea), admin.organization_rate_limits(uuid) TO kourou_api;
