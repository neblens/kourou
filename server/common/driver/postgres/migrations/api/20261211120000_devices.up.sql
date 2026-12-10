DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_devices') THEN
    CREATE ROLE kourou_devices NOLOGIN;
  END IF;
END
$$;

GRANT USAGE ON SCHEMA api TO kourou_devices;

-- The devices process's only ways into this schema: change each by adding a new function, never in place, so either side upgrades alone.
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

GRANT EXECUTE ON FUNCTION api.download_file(uuid, uuid, uuid, uuid), api.add_downloaded_bytes(uuid, date, bigint), api.downloaded_bytes(uuid, date) TO kourou_devices;
