CREATE TABLE admin.operators (
  name text NOT NULL CHECK (name ~ '^[A-Za-z0-9._-]{1,64}$' AND name NOT IN ('.', '..', '_default')),
  fingerprint text PRIMARY KEY,
  created_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz
);

CREATE UNIQUE INDEX operators_active_name ON admin.operators (name) WHERE revoked_at IS NULL;

CREATE FUNCTION admin.register_operator(name text, fingerprint text)
RETURNS admin.operators
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
  registered admin.operators;
BEGIN
  INSERT INTO admin.operators AS o (name, fingerprint) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING o.* INTO registered;
  IF FOUND THEN
    RETURN registered;
  END IF;
  SELECT * INTO registered FROM admin.operators o WHERE o.fingerprint = $2;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'operator % is already active with another certificate: register under a new name, then revoke %', $1, $1 USING ERRCODE = 'unique_violation';
  END IF;
  IF registered.revoked_at IS NOT NULL THEN
    RAISE EXCEPTION 'certificate % is revoked', $2 USING ERRCODE = 'KO001';
  END IF;
  IF registered.name <> $1 THEN
    RAISE EXCEPTION 'certificate % is already the operator %', $2, registered.name USING ERRCODE = 'unique_violation';
  END IF;
  RETURN registered;
END
$$;

GRANT SELECT, INSERT, UPDATE ON admin.operators TO kourou_admin;
GRANT EXECUTE ON FUNCTION admin.register_operator(text, text) TO kourou_admin;
