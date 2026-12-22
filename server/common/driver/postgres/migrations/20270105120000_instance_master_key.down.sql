DROP FUNCTION admin.record_api_instance(text, text, jsonb, jsonb);

CREATE FUNCTION admin.record_api_instance(instance text, version text, config jsonb)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config) VALUES ('api', $1, $2, $3)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, seen_at = now()
$$;

DROP FUNCTION admin.record_devices_instance(text, text, jsonb, jsonb);

CREATE FUNCTION admin.record_devices_instance(instance text, version text, config jsonb)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config) VALUES ('devices', $1, $2, $3)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, seen_at = now()
$$;

GRANT EXECUTE ON FUNCTION admin.record_api_instance(text, text, jsonb) TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.record_devices_instance(text, text, jsonb) TO kourou_devices;

ALTER TABLE admin.install_instances DROP COLUMN master_key;
