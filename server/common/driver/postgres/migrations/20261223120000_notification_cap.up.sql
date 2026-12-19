ALTER TABLE admin.organizations ADD COLUMN max_pending_notifications bigint CHECK (max_pending_notifications >= 100);

CREATE FUNCTION admin.max_pending_notifications(organization_id uuid)
RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  SELECT o.max_pending_notifications FROM admin.organizations o WHERE o.id = $1
$$;

DELETE FROM api.jobs j WHERE j.kind = 'notify-upload' AND NOT EXISTS (SELECT 1 FROM api.subscriptions s WHERE s.id::text = j.payload->>'subscription_id');

DROP INDEX api.jobs_notify_upload_subscription;
ALTER TABLE api.jobs ADD COLUMN subscription_id uuid GENERATED ALWAYS AS (CASE WHEN kind = 'notify-upload' THEN (payload->>'subscription_id')::uuid END) STORED
  REFERENCES api.subscriptions (id) ON DELETE CASCADE;
CREATE INDEX jobs_subscription_id ON api.jobs (subscription_id) WHERE subscription_id IS NOT NULL;

ALTER TABLE api.subscriptions ADD COLUMN pending integer NOT NULL DEFAULT 0;
UPDATE api.subscriptions s SET pending = j.n
  FROM (SELECT subscription_id, count(*) AS n FROM api.jobs WHERE subscription_id IS NOT NULL GROUP BY subscription_id) j
  WHERE s.id = j.subscription_id;

CREATE FUNCTION api.count_pending_notifications()
RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
  UPDATE api.subscriptions SET pending = pending + CASE TG_OP WHEN 'INSERT' THEN 1 ELSE -1 END
    WHERE id = coalesce(NEW.subscription_id, OLD.subscription_id);
  RETURN NULL;
END
$$;

CREATE TRIGGER jobs_count_pending_notifications AFTER INSERT OR DELETE ON api.jobs
  FOR EACH ROW EXECUTE FUNCTION api.count_pending_notifications();

GRANT UPDATE (pending) ON api.subscriptions TO kourou_api;
GRANT EXECUTE ON FUNCTION admin.max_pending_notifications(uuid) TO kourou_api;
