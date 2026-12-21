CREATE FUNCTION api.install_lateness(late_before timestamptz, purge_before timestamptz)
RETURNS TABLE (jobs bigint, failing_purges bigint, uploads bigint, notifications bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT
    (SELECT count(*) FROM api.jobs j WHERE run_after < late_before
      AND NOT EXISTS (SELECT 1 FROM api.jobs r WHERE r.organization_id = j.organization_id AND r.kind = j.kind AND r.claimed_until > now())),
    (SELECT count(*) FROM api.jobs WHERE kind = 'purge-files' AND last_error <> ''),
    (SELECT count(*) FROM api.builds WHERE canceled_at IS NULL AND size IS NULL AND upload_expires_at < late_before),
    (SELECT count(*) FROM api.notifications WHERE created_at < purge_before)
$$;

GRANT EXECUTE ON FUNCTION api.install_lateness(timestamptz, timestamptz) TO kourou_admin;
