-- The last Meet subscription verification the setup and health tabs show. Times are
-- timestamptz; issues are field-level setup steps, never provider bodies or secrets.
CREATE TABLE subscription_setup_state (
  id SMALLINT PRIMARY KEY,
  status TEXT NOT NULL DEFAULT 'unverified',
  issues JSONB NOT NULL DEFAULT '[]',
  next_action TEXT NOT NULL DEFAULT '',
  ref TEXT NOT NULL DEFAULT '',
  topic TEXT NOT NULL DEFAULT '',
  raw_targets TEXT NOT NULL DEFAULT '',
  checked_at TIMESTAMPTZ,
  updated_at TIMESTAMPTZ NOT NULL
);