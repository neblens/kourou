REVOKE EXECUTE ON FUNCTION api.downloaded_bytes(uuid, date) FROM kourou_devices;
DROP FUNCTION api.add_downloaded_bytes(uuid, date, bigint);
DROP FUNCTION api.download_file(uuid, uuid, uuid, uuid);
REVOKE USAGE ON SCHEMA api FROM kourou_devices;
