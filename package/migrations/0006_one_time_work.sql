-- Records work that runs once for the life of an install, such as the resend of lost events.
CREATE TABLE one_time_work (name TEXT PRIMARY KEY, done_at TIMESTAMPTZ NOT NULL);
