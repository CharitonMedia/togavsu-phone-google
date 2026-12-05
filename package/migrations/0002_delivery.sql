ALTER TABLE meeting_participants DROP CONSTRAINT meeting_participants_provider_meeting_id_fkey;
ALTER TABLE artifacts ADD COLUMN drive_file_id TEXT;
CREATE TABLE event_outbox (
 event_key TEXT PRIMARY KEY,
 contract TEXT NOT NULL,
 action TEXT NOT NULL,
 payload JSONB NOT NULL,
 sent BOOLEAN NOT NULL DEFAULT false,
 created_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE workspace_pushes (
 message_id TEXT PRIMARY KEY,
 body JSONB NOT NULL,
 dismissed BOOLEAN NOT NULL DEFAULT false,
 processed BOOLEAN NOT NULL DEFAULT false,
 received_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE workspace_subscription (
 target TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE meet_conferences (
 name TEXT PRIMARY KEY,
 provider_meeting_id TEXT NOT NULL,
 started_at TIMESTAMPTZ NOT NULL,
 ended_at TIMESTAMPTZ,
 CHECK(ended_at IS NULL OR ended_at>=started_at)
);
