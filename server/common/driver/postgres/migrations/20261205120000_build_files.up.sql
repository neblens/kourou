ALTER TABLE builds
  ADD COLUMN size bigint,
  ADD COLUMN sha256 text,
  ADD COLUMN object uuid,
  ADD COLUMN failure_reason text NOT NULL DEFAULT '',
  ADD CONSTRAINT builds_state CHECK (state IN ('pending', 'ready', 'failed')),
  ADD CONSTRAINT builds_file CHECK (num_nulls(size, sha256, object) = CASE WHEN state = 'ready' THEN 0 ELSE 3 END),
  ADD CONSTRAINT builds_failure_reason CHECK ((state = 'failed') = (failure_reason <> ''));
