CREATE TABLE jobs (
  id uuid PRIMARY KEY,
  organisation_id uuid NOT NULL REFERENCES organisations (id),
  kind text NOT NULL,
  payload jsonb NOT NULL,
  attempts integer NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT ''
);

CREATE INDEX jobs_kind_run_after ON jobs (kind, run_after);

INSERT INTO jobs (id, organisation_id, kind, payload)
SELECT gen_random_uuid(), organisation_id, 'purge-files', jsonb_agg(file)
FROM (
  SELECT m.organisation_id,
    jsonb_build_object('version_id', v.id, 'file', f.file, 'object', coalesce(u.object, f.object), 'storage_upload_id', coalesce(u.storage_upload_id, '')) AS file,
    row_number() OVER (PARTITION BY m.organisation_id) AS position
  FROM versions v JOIN models m ON m.id = v.model_id
  CROSS JOIN LATERAL (VALUES ('config', v.config_object), ('weights', v.weights_object)) AS f (file, object)
  LEFT JOIN uploads u ON u.version_id = v.id AND u.file = f.file
  WHERE v.cancelled_at IS NOT NULL AND coalesce(u.object, f.object) IS NOT NULL
) leftover
GROUP BY organisation_id, (position - 1) / 100;

DELETE FROM uploads u USING versions v WHERE v.id = u.version_id AND v.cancelled_at IS NOT NULL;

UPDATE versions SET config_object = NULL, weights_object = NULL
WHERE cancelled_at IS NOT NULL AND (config_object IS NOT NULL OR weights_object IS NOT NULL);
