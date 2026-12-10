GRANT EXECUTE ON FUNCTION admin.download_limit(uuid) TO kourou_api;
REVOKE EXECUTE ON FUNCTION admin.download_limit(uuid) FROM kourou_devices;
DROP FUNCTION admin.service_account_active(uuid);
REVOKE USAGE ON SCHEMA admin FROM kourou_devices;
