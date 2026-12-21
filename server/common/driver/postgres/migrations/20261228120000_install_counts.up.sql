CREATE FUNCTION api.install_counts()
RETURNS TABLE (models bigint, uploads bigint, pending_notifications bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT
    (SELECT count(*) FROM api.models),
    (SELECT count(*) FROM api.uploads),
    (SELECT count(*) FROM api.jobs WHERE kind = 'notify-upload')
$$;

GRANT EXECUTE ON FUNCTION api.install_counts() TO kourou_admin;
