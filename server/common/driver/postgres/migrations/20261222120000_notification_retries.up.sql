CREATE TABLE api.notification_settings (
  organization_id uuid PRIMARY KEY,
  retries smallint NOT NULL CHECK (retries BETWEEN 11 AND 16)
);

CREATE FUNCTION api.notification_retries(organization_id uuid)
RETURNS integer
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT coalesce((SELECT s.retries FROM api.notification_settings s WHERE s.organization_id = $1), 14)
$$;

GRANT SELECT, INSERT, UPDATE ON api.notification_settings TO kourou_api;
GRANT EXECUTE ON FUNCTION api.notification_retries(uuid) TO kourou_admin, kourou_api;
