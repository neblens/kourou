ALTER TABLE api.tag_limits
  DROP CONSTRAINT tag_limits_storage_limit_check,
  ADD CONSTRAINT tag_limits_storage_limit_check CHECK (storage_limit >= -1),
  ADD COLUMN download_limit bigint NOT NULL DEFAULT -1 CHECK (download_limit >= -1);

CREATE FUNCTION api.tag_download_limits(organization_id uuid, month date, tags jsonb)
RETURNS TABLE (key text, value text, download_limit bigint, bytes bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT l.key, l.value, l.download_limit, coalesce(d.bytes, 0)
  FROM jsonb_each_text($3) AS t(key, value)
  JOIN api.tag_limits l ON l.organization_id = $1 AND l.key = t.key AND l.value = t.value
  LEFT JOIN api.tag_download_usage d ON d.organization_id = $1 AND d.key = l.key AND d.value = l.value AND d.month = $2
  WHERE l.download_limit <> -1
$$;

GRANT EXECUTE ON FUNCTION api.tag_download_limits(uuid, date, jsonb) TO kourou_devices;
