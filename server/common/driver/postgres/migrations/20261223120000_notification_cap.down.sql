DROP TRIGGER jobs_count_pending_notifications ON api.jobs;
DROP FUNCTION api.count_pending_notifications();
ALTER TABLE api.subscriptions DROP COLUMN pending;
ALTER TABLE api.jobs DROP COLUMN subscription_id;
CREATE INDEX jobs_notify_upload_subscription ON api.jobs ((payload->>'subscription_id')) WHERE kind = 'notify-upload';
DROP FUNCTION admin.max_pending_notifications(uuid);
ALTER TABLE admin.organizations DROP COLUMN max_pending_notifications;
