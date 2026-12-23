DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM admin.organizations WHERE storage_location IS NOT NULL) THEN
    RAISE EXCEPTION 'organizations attached to a storage location other than default exist: attach them to default, which needs their builds deleted and their uploads canceled, before rolling back, since this rollback would send their next builds to the default one';
  END IF;
END $$;

DROP FUNCTION admin.record_api_instance(text, text, jsonb, jsonb, jsonb);

CREATE FUNCTION admin.record_api_instance(instance text, version text, config jsonb, master_key jsonb DEFAULT NULL)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config, master_key) VALUES ('api', $1, $2, $3, $4)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, master_key = EXCLUDED.master_key, seen_at = now()
$$;

GRANT EXECUTE ON FUNCTION admin.record_api_instance(text, text, jsonb, jsonb) TO kourou_api;

DROP FUNCTION api.organization_builds(uuid);
DROP FUNCTION admin.storage_location_names();
DROP FUNCTION admin.organization_location(uuid);

ALTER TABLE admin.install_instances DROP COLUMN locations;
ALTER TABLE admin.organizations DROP COLUMN storage_location;
