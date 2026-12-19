ALTER TABLE admin.organizations ADD COLUMN max_replay_notifications bigint CHECK (max_replay_notifications >= 1);

CREATE FUNCTION admin.max_replay_notifications(organization_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT o.max_replay_notifications FROM admin.organizations o WHERE o.id = $1
$$;

CREATE TABLE api.notifications (
  id uuid PRIMARY KEY,
  organization_id uuid NOT NULL,
  created_at timestamptz NOT NULL,
  event jsonb NOT NULL,
  deleted_tags jsonb
);

CREATE INDEX notifications_organization_id_created_at ON api.notifications (organization_id, created_at, id);
CREATE INDEX notifications_created_at ON api.notifications (created_at);

GRANT SELECT, INSERT, DELETE ON api.notifications TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.max_replay_notifications(uuid) TO kourou_api;
