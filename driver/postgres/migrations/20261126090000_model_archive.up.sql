INSERT INTO jobs (id, organisation_id, kind, payload)
SELECT uuidv7(), organisation_id, 'purge-files', jsonb_agg(file)
FROM (
  SELECT m.organisation_id,
    jsonb_build_object('version_id', v.id, 'file', f.file, 'object', coalesce(u.object, f.object), 'storage_upload_id', coalesce(u.storage_upload_id, '')) AS file,
    row_number() OVER (PARTITION BY m.organisation_id) AS position
  FROM versions v JOIN models m ON m.id = v.model_id
  CROSS JOIN LATERAL (VALUES ('config', v.config_object), ('weights', v.weights_object)) AS f (file, object)
  LEFT JOIN uploads u ON u.version_id = v.id AND u.file = f.file
  WHERE coalesce(u.object, f.object) IS NOT NULL
) leftover
GROUP BY organisation_id, (position - 1) / 100;

DELETE FROM uploads;
DELETE FROM versions;

DROP INDEX versions_unfinished;

ALTER TABLE versions
  DROP COLUMN config_size,
  DROP COLUMN config_sha256,
  DROP COLUMN config_object,
  DROP COLUMN weights_size,
  DROP COLUMN weights_sha256,
  DROP COLUMN weights_object,
  ADD COLUMN size bigint,
  ADD COLUMN sha256 text NOT NULL,
  ADD COLUMN object uuid,
  ADD COLUMN check_state text NOT NULL DEFAULT 'pending' CHECK (check_state IN ('pending', 'accepted', 'refused')),
  ADD COLUMN check_reason text NOT NULL DEFAULT '';

CREATE INDEX versions_unfinished ON versions (upload_expires_at) WHERE cancelled_at IS NULL AND size IS NULL;

ALTER TABLE uploads DROP CONSTRAINT uploads_pkey, DROP COLUMN file, ADD PRIMARY KEY (version_id);

ALTER TABLE organisations ADD COLUMN max_archive_size bigint;

UPDATE organisations SET max_archive_size = max_weights_size;

ALTER TABLE organisations DROP COLUMN max_config_size, DROP COLUMN max_weights_size;
