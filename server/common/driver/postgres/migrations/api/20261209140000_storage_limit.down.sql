DROP FUNCTION api.used_storage(uuid);
DROP VIEW api.build_usage;
REVOKE USAGE ON SCHEMA api FROM kourou_admin;
