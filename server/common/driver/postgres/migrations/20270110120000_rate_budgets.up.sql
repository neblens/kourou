CREATE UNLOGGED TABLE api.rate_budgets (
  name text PRIMARY KEY,
  full_at timestamptz NOT NULL
) WITH (fillfactor = 50);

CREATE FUNCTION api.spend_rate_budgets(names text[], requests integer[], intervals interval[])
RETURNS interval
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp SET plan_cache_mode = force_generic_plan
AS $$
DECLARE
  spent_at timestamptz;
  wait interval;
BEGIN
  INSERT INTO api.rate_budgets AS b (name, full_at)
  SELECT s.name, '-infinity' FROM unnest(names) AS s(name) ORDER BY s.name
  ON CONFLICT (name) DO UPDATE SET full_at = b.full_at WHERE false;

  spent_at := clock_timestamp();

  SELECT max(b.full_at - spent_at - s.step * (s.burst - 1)) INTO wait
  FROM unnest(names, requests, intervals) AS s(name, burst, step)
  JOIN api.rate_budgets b ON b.name = s.name;
  IF wait > interval '0' THEN
    RETURN wait;
  END IF;

  UPDATE api.rate_budgets b SET full_at = greatest(b.full_at, spent_at) + s.step
  FROM unnest(names, intervals) AS s(name, step)
  WHERE b.name = s.name;
  RETURN interval '0';
END
$$;

GRANT SELECT, INSERT, UPDATE, DELETE ON api.rate_budgets TO kourou_api;
GRANT EXECUTE ON FUNCTION api.spend_rate_budgets(text[], integer[], interval[]) TO kourou_api;
