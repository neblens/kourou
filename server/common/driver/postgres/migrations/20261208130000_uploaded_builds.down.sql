INSERT INTO jobs (id, organisation_id, kind, payload)
SELECT uuidv7(), organisation_id, 'purge-files', jsonb_agg(jsonb_build_object('version_id', version_id, 'file', 'build', 'object', object, 'storage_upload_id', storage_upload_id))
FROM (
  SELECT m.organisation_id, b.version_id, coalesce(u.object, b.object) AS object, coalesce(u.storage_upload_id, '') AS storage_upload_id, (row_number() OVER (PARTITION BY m.organisation_id ORDER BY b.id) - 1) / 100 AS batch
  FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
  LEFT JOIN uploads u ON u.id = b.id
  WHERE coalesce(u.object, b.object) IS NOT NULL
) f
GROUP BY organisation_id, batch;
DELETE FROM uploads WHERE build_id IS NOT NULL;
DROP INDEX uploads_build_id;
DROP INDEX uploads_version_id;
ALTER TABLE uploads DROP CONSTRAINT uploads_file;
ALTER TABLE uploads DROP COLUMN build_id;
ALTER TABLE uploads DROP CONSTRAINT uploads_pkey;
ALTER TABLE uploads DROP COLUMN id;
ALTER TABLE uploads ADD PRIMARY KEY (version_id);
DROP TABLE builds;
