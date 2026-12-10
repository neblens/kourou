DELETE FROM api.jobs WHERE kind = 'notify-upload';

DROP INDEX api.jobs_claimed_by_organisation;

ALTER TABLE api.jobs DROP COLUMN claimed_until;

DROP INDEX api.jobs_notify_upload_subscription;

DROP TABLE api.subscriptions;
