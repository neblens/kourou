ALTER TABLE admin.install_instances ADD COLUMN master_key jsonb;

DROP FUNCTION admin.record_api_instance(text, text, jsonb);

CREATE FUNCTION admin.record_api_instance(instance text, version text, config jsonb, master_key jsonb DEFAULT NULL)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config, master_key) VALUES ('api', $1, $2, $3, $4)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, master_key = EXCLUDED.master_key, seen_at = now()
$$;

DROP FUNCTION admin.record_devices_instance(text, text, jsonb);

CREATE FUNCTION admin.record_devices_instance(instance text, version text, config jsonb, master_key jsonb DEFAULT NULL)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config, master_key) VALUES ('devices', $1, $2, $3, $4)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, master_key = EXCLUDED.master_key, seen_at = now()
$$;

GRANT EXECUTE ON FUNCTION admin.record_api_instance(text, text, jsonb, jsonb) TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.record_devices_instance(text, text, jsonb, jsonb) TO kourou_devices;
