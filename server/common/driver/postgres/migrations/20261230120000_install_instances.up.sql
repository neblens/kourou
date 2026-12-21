CREATE TABLE admin.install_instances (
  process text NOT NULL,
  instance text NOT NULL,
  version text NOT NULL,
  started_at timestamptz NOT NULL DEFAULT now(),
  seen_at timestamptz NOT NULL DEFAULT now(),
  config jsonb NOT NULL,
  PRIMARY KEY (process, instance)
);

CREATE FUNCTION admin.record_api_instance(instance text, version text, config jsonb)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config) VALUES ('api', $1, $2, $3)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, seen_at = now()
$$;

CREATE FUNCTION admin.forget_api_instance(instance text)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  DELETE FROM admin.install_instances WHERE process = 'api' AND instance = $1
$$;

CREATE FUNCTION admin.record_devices_instance(instance text, version text, config jsonb)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  INSERT INTO admin.install_instances (process, instance, version, config) VALUES ('devices', $1, $2, $3)
  ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, seen_at = now()
$$;

CREATE FUNCTION admin.forget_devices_instance(instance text)
RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  DELETE FROM admin.install_instances WHERE process = 'devices' AND instance = $1
$$;

GRANT SELECT, INSERT, UPDATE, DELETE ON admin.install_instances TO kourou_admin;
GRANT EXECUTE ON FUNCTION admin.record_api_instance(text, text, jsonb), admin.forget_api_instance(text) TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.record_devices_instance(text, text, jsonb), admin.forget_devices_instance(text) TO kourou_devices;
