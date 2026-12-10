CREATE TABLE api.download_usage (
  organisation_id uuid NOT NULL,
  month date NOT NULL,
  bytes bigint NOT NULL,
  PRIMARY KEY (organisation_id, month)
);

GRANT SELECT, INSERT, UPDATE ON api.download_usage TO kourou_api;

CREATE FUNCTION api.downloaded_bytes(organisation_id uuid, month date)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT coalesce((SELECT d.bytes FROM api.download_usage d WHERE d.organisation_id = $1 AND d.month = $2), 0)
$$;

GRANT EXECUTE ON FUNCTION api.downloaded_bytes(uuid, date) TO kourou_admin, kourou_api;
