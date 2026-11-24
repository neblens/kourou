DROP TABLE uploads;
DROP INDEX versions_unfinished;
ALTER TABLE versions DROP COLUMN upload_expires_at, DROP COLUMN cancelled_at;
ALTER TABLE organisations DROP COLUMN max_weights_size, DROP COLUMN max_config_size;
