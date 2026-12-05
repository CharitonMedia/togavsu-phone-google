-- Google Voice and Meet provider state. Times are timestamptz. Opaque provider ids
-- only; no copied contact fields.
CREATE TABLE received_events (
  event_id TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  received_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE contract_results (
  request_id TEXT PRIMARY KEY,
  contract TEXT NOT NULL,
  operation TEXT NOT NULL,
  result_json JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE meetings (
  provider_meeting_id TEXT PRIMARY KEY,
  calendar_event_id TEXT NOT NULL,
  google_event_id TEXT NOT NULL,
  join_url TEXT NOT NULL,
  topic TEXT NOT NULL DEFAULT '',
  host_provider_user_id TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX meetings_calendar_event_id ON meetings (calendar_event_id);
CREATE UNIQUE INDEX meetings_google_event_id ON meetings (google_event_id);

CREATE TABLE meeting_participants (
  provider_meeting_id TEXT NOT NULL REFERENCES meetings (provider_meeting_id) ON DELETE CASCADE,
  participant_id TEXT NOT NULL,
  provider_user_id TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (provider_meeting_id, participant_id)
);

CREATE TABLE artifacts (
  ref TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('audio', 'video', 'chat', 'transcript', 'summary')),
  content_type TEXT NOT NULL,
  body BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE voice_imports (
  provider_call_id TEXT PRIMARY KEY,
  raw_event JSONB NOT NULL,
  imported_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE health_state (
  id SMALLINT PRIMARY KEY,
  voice_capture_available BOOLEAN NOT NULL DEFAULT false,
  last_voice_sync_at TIMESTAMPTZ,
  last_meet_event_at TIMESTAMPTZ,
  last_error TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL
);
