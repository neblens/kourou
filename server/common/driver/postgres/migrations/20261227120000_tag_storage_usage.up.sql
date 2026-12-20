CREATE TABLE api.tag_storage_usage (
  organization_id uuid NOT NULL,
  key text NOT NULL,
  value text NOT NULL,
  month date NOT NULL,
  bytes bigint NOT NULL,
  PRIMARY KEY (organization_id, key, value, month)
);

INSERT INTO api.tag_storage_usage (organization_id, key, value, month, bytes)
SELECT m.organization_id, t.key, t.value, date_trunc('month', now() AT TIME ZONE 'UTC')::date, coalesce(sum(b.size), 0)
FROM api.model_tags t JOIN api.models m ON m.id = t.model_id
LEFT JOIN api.versions v ON v.model_id = m.id LEFT JOIN api.builds b ON b.version_id = v.id
GROUP BY m.organization_id, t.key, t.value;

GRANT SELECT, INSERT, UPDATE ON api.tag_storage_usage TO kourou_api;
