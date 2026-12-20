CREATE TABLE api.tag_download_usage (
  organization_id uuid NOT NULL,
  key text NOT NULL,
  value text NOT NULL,
  month date NOT NULL,
  bytes bigint NOT NULL,
  PRIMARY KEY (organization_id, key, value, month)
);

CREATE FUNCTION api.add_tag_downloaded_bytes(organization_id uuid, key text, value text, month date, bytes bigint)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO api.tag_download_usage AS d (organization_id, key, value, month, bytes) VALUES ($1, $2, $3, $4, $5)
  ON CONFLICT (organization_id, key, value, month) DO UPDATE SET bytes = d.bytes + EXCLUDED.bytes
$$;

DROP FUNCTION api.download_file(uuid, uuid, uuid, uuid);

CREATE FUNCTION api.download_file(organization_id uuid, model_id uuid, version_id uuid, build_id uuid)
RETURNS TABLE (id uuid, runtime text, quantization text, size bigint, sha256 text, created_at timestamptz, object text, tags jsonb)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT f.id, f.runtime, f.quantization, f.size, f.sha256, f.created_at, f.object::text,
    coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM api.model_tags t WHERE t.model_id = m.id), '{}')
  FROM api.builds f JOIN api.versions v ON v.id = f.version_id JOIN api.models m ON m.id = v.model_id
  WHERE m.organization_id = $1 AND m.id = $2 AND v.id = $3 AND f.id = $4 AND f.size IS NOT NULL
$$;

GRANT SELECT ON api.tag_download_usage TO kourou_api;
GRANT EXECUTE ON FUNCTION api.download_file(uuid, uuid, uuid, uuid), api.add_tag_downloaded_bytes(uuid, text, text, date, bigint) TO kourou_devices;
