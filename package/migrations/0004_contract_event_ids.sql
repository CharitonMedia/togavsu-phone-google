-- Preserve the same core and contract event id across delivery retries.
ALTER TABLE event_outbox ADD COLUMN event_id UUID NOT NULL DEFAULT gen_random_uuid();
