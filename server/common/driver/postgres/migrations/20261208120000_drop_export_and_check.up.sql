DELETE FROM jobs WHERE kind IN ('check-model', 'export-model');
INSERT INTO jobs (id, organisation_id, kind, payload)
SELECT uuidv7(), organisation_id, 'purge-files', jsonb_agg(jsonb_build_object('version_id', version_id, 'file', 'build', 'object', object, 'storage_upload_id', ''))
FROM (
  SELECT m.organisation_id, b.version_id, b.object, (row_number() OVER (PARTITION BY m.organisation_id ORDER BY b.id) - 1) / 100 AS batch
  FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
  WHERE b.object IS NOT NULL
) f
GROUP BY organisation_id, batch;
DROP TABLE builds;
DROP TABLE profiles;
ALTER TABLE versions DROP COLUMN check_state, DROP COLUMN check_reason;
