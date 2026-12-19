DROP TABLE api.notifications;
DROP FUNCTION admin.max_replay_notifications(uuid);
ALTER TABLE admin.organizations DROP COLUMN max_replay_notifications;
