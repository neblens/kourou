ALTER TABLE builds
  DROP CONSTRAINT builds_failure_reason,
  DROP CONSTRAINT builds_file,
  DROP CONSTRAINT builds_state,
  DROP COLUMN failure_reason,
  DROP COLUMN object,
  DROP COLUMN sha256,
  DROP COLUMN size;
