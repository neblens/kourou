ALTER TABLE admin.organisations ADD COLUMN download_limit bigint NOT NULL DEFAULT -1;

CREATE FUNCTION admin.download_limit(organisation_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT o.download_limit FROM admin.organisations o WHERE o.id = $1
$$;

GRANT EXECUTE ON FUNCTION admin.download_limit(uuid) TO kourou_api;
