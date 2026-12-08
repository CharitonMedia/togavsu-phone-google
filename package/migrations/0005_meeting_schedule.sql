-- The booked start is sent as scheduled_start_at on the meeting's events.
ALTER TABLE meetings ADD COLUMN scheduled_start_at TIMESTAMPTZ;
