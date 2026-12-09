DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_admin') THEN
    CREATE ROLE kourou_admin NOLOGIN;
  END IF;
END
$$;

-- A build holds its stored size, its declared size while its upload is unexpired, then the bytes it received until the sweep cancels it.
CREATE VIEW api.build_usage AS
  SELECT b.version_id, coalesce(b.size, CASE WHEN b.upload_expires_at > now() THEN u.size ELSE u.received END, 0) AS used
  FROM api.builds b LEFT JOIN api.uploads u ON u.id = b.id;

GRANT SELECT ON api.build_usage TO kourou_api;

CREATE FUNCTION api.used_storage(organisation_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT coalesce(sum(s.used), 0)::bigint
  FROM api.build_usage s JOIN api.versions v ON v.id = s.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organisation_id = $1
$$;

GRANT USAGE ON SCHEMA api TO kourou_admin;
GRANT EXECUTE ON FUNCTION api.used_storage(uuid) TO kourou_admin, kourou_api;
