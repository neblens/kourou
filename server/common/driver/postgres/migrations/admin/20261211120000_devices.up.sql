DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kourou_devices') THEN
    CREATE ROLE kourou_devices NOLOGIN;
  END IF;
END
$$;

GRANT USAGE ON SCHEMA admin TO kourou_devices;

-- How the API and the devices process refuse a link once its service account is withdrawn: change it by adding a new function, never in place.
CREATE FUNCTION admin.service_account_active(id uuid)
RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT EXISTS (SELECT 1 FROM admin.service_accounts s WHERE s.id = $1 AND s.withdrawn_at IS NULL)
$$;

GRANT EXECUTE ON FUNCTION admin.service_account_active(uuid) TO kourou_api, kourou_devices;
GRANT EXECUTE ON FUNCTION admin.download_limit(uuid) TO kourou_devices;
REVOKE EXECUTE ON FUNCTION admin.download_limit(uuid) FROM kourou_api;
