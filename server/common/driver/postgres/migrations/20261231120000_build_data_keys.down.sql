DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM api.builds WHERE data_key IS NOT NULL) THEN
    RAISE EXCEPTION 'encrypted builds exist: delete them before rolling back, since this rollback would make them unreadable';
  END IF;
END $$;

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

GRANT EXECUTE ON FUNCTION api.download_file(uuid, uuid, uuid, uuid) TO kourou_devices;

ALTER TABLE api.builds DROP COLUMN data_key;
