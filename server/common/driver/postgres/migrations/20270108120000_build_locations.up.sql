ALTER TABLE api.builds ADD COLUMN location text NOT NULL DEFAULT 'default';

CREATE INDEX builds_location ON api.builds (location) WHERE location <> 'default' AND canceled_at IS NULL;

DROP FUNCTION api.download_file(uuid, uuid, uuid, uuid);

CREATE FUNCTION api.download_file(organization_id uuid, model_id uuid, version_id uuid, build_id uuid)
RETURNS TABLE (id uuid, runtime text, quantization text, size bigint, sha256 text, created_at timestamptz, location text, object text, data_key text, tags jsonb)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT f.id, f.runtime, f.quantization, f.size, f.sha256, f.created_at, f.location, f.object::text, f.data_key,
    coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM api.model_tags t WHERE t.model_id = m.id), '{}')
  FROM api.builds f JOIN api.versions v ON v.id = f.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organization_id = $1 AND m.id = $2 AND v.id = $3 AND f.id = $4 AND f.size IS NOT NULL
$$;

CREATE FUNCTION admin.api_storage_location(name text)
RETURNS TABLE (bucket text, region text, endpoint text, credentials text, wrapped_credentials text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT l.bucket, l.region, l.endpoint, l.api_credentials, l.api_wrapped_credentials
  FROM admin.storage_locations l WHERE l.name = $1
$$;

CREATE FUNCTION admin.devices_storage_location(name text)
RETURNS TABLE (bucket text, region text, endpoint text, credentials text, wrapped_credentials text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT l.bucket, l.region, l.endpoint, l.devices_credentials, l.devices_wrapped_credentials
  FROM admin.storage_locations l WHERE l.name = $1
$$;

CREATE FUNCTION admin.has_wrapped_locations()
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT EXISTS (SELECT 1 FROM admin.storage_locations l WHERE l.api_wrapped_credentials IS NOT NULL OR l.devices_wrapped_credentials IS NOT NULL)
$$;

-- A canceled build keeps its row forever, so only its pending removal still counts.
CREATE FUNCTION api.storage_location_organizations(name text)
RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT m.organization_id
  FROM api.builds b JOIN api.versions v ON v.id = b.version_id JOIN api.models m ON m.id = v.model_id
  WHERE b.location = $1 AND b.location <> 'default' AND b.canceled_at IS NULL
  UNION
  SELECT j.organization_id FROM api.jobs j
  WHERE j.kind = 'purge-files' AND j.payload @> jsonb_build_array(jsonb_build_object('location', $1))
$$;

GRANT EXECUTE ON FUNCTION api.download_file(uuid, uuid, uuid, uuid), admin.devices_storage_location(text) TO kourou_devices;
GRANT EXECUTE ON FUNCTION admin.api_storage_location(text), admin.has_wrapped_locations() TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.has_wrapped_locations(), api.storage_location_organizations(text) TO kourou_admin;
