DROP FUNCTION api.tag_download_limits(uuid, date, jsonb);

DELETE FROM api.tag_limits WHERE storage_limit = -1;

ALTER TABLE api.tag_limits
  DROP COLUMN download_limit,
  DROP CONSTRAINT tag_limits_storage_limit_check,
  ADD CONSTRAINT tag_limits_storage_limit_check CHECK (storage_limit >= 0);
