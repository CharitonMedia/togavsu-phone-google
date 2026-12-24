package phonegoogle

import "context"

// ResendLostEvents queues every delivered contract event for one more delivery, once for
// the life of the install. The core accepted those events, so they are marked sent, but an
// earlier Phone module refused them. Each gets a new event id because the core drops an id
// it has already queued. Failed and waiting rows are left as they are. It reports how many
// events it queued; every later call queues none.
func (s *Server) ResendLostEvents(ctx context.Context) (int, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	claim, err := tx.ExecContext(ctx, `INSERT INTO one_time_work(name,done_at) VALUES('resend_lost_events',$1) ON CONFLICT DO NOTHING`, s.now())
	if err != nil {
		return zero, err
	}
	claimed, err := claim.RowsAffected()
	if err != nil {
		return zero, err
	}
	if claimed == int64(zero) {
		return zero, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE event_outbox SET sent=false,attempts=0,last_error='',event_id=gen_random_uuid() WHERE sent`)
	if err != nil {
		return zero, err
	}
	queued, err := res.RowsAffected()
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	return int(queued), nil
}
