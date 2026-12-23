ALTER TABLE admin.organizations ADD COLUMN storage_location text REFERENCES admin.storage_locations (name);

ALTER TABLE admin.install_instances ADD COLUMN locations jsonb;

CREATE FUNCTION admin.organization_location(organization_id uuid)
RETURNS TABLE (name text, region text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT l.name, l.region
  FROM admin.organizations o LEFT JOIN admin.storage_locations l ON l.name = o.storage_location
  WHERE o.id = $1
$$;

CREATE FUNCTION admin.storage_location_names()
RETURNS TABLE (id uuid, name text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT l.id, l.name FROM admin.storage_locations l ORDER BY l.id
$$;

-- An expired upload counts until the sweep cancels it, since its files are still in the bucket.
CREATE FUNCTION api.organization_builds(organization_id uuid)
RETURNS TABLE (stored bigint, unfinished bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT count(*) FILTER (WHERE b.size IS NOT NULL), count(*) FILTER (WHERE b.size IS NULL)
  FROM api.builds b JOIN api.versions v ON v.id = b.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organization_id = $1 AND b.canceled_at IS NULL
$$;

DROP FUNCTION admin.record_api_instance(text, text, jsonb, jsonb);

CREATE FUNCTION admin.record_api_instance(instance text, version text, config jsonb, master_key jsonb DEFAULT NULL, locations jsonb DEFAULT NULL)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config, master_key, locations) VALUES ('api', $1, $2, $3, $4, $5)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, master_key = EXCLUDED.master_key, locations = EXCLUDED.locations, seen_at = now()
$$;

GRANT EXECUTE ON FUNCTION admin.organization_location(uuid), admin.storage_location_names(), admin.record_api_instance(text, text, jsonb, jsonb, jsonb) TO kourou_api;
GRANT EXECUTE ON FUNCTION api.organization_builds(uuid) TO kourou_admin;
