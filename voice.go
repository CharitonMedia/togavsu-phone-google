package phonegoogle

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Exact event names from Google's Voice audit appendix:
// https://developers.google.com/admin-sdk/reports/v1/appendix/activity/voice
// Other audit events are stored as skipped; they are not completed calls.
type voiceMapping struct {
	direction, result string
	voicemail         bool
}

var voiceMappings = map[string]voiceMapping{
	"call_placed": {"outbound", "connected", false}, "call_received": {"inbound", "connected", false},
	"call_missed": {"inbound", "missed", false}, "voicemail_received": {"inbound", "voicemail", true},
}

func (s *Server) importVoice(ctx context.Context, backfilled bool) (int, error) {
	return s.importVoiceRange(ctx, backfilled, "", "")
}
func (s *Server) importVoiceRange(ctx context.Context, backfilled bool, from, to string) (int, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if !backfilled && from == "" {
		var last sql.NullTime
		if err := s.c.DB.QueryRowContext(ctx, `SELECT last_voice_sync_at FROM health_state WHERE id=$1`, one).Scan(&last); err != nil && err != sql.ErrNoRows {
			return zero, err
		}
		if last.Valid {
			lookback, err := strconv.Atoi(s.setting(ctx, "voice_sync_lookback_seconds"))
			if err != nil || lookback < zero {
				return zero, fmt.Errorf("Voice lookback setting is invalid")
			}
			from = last.Time.Add(-secondsDuration(lookback)).Format(time.RFC3339Nano)
		}
	}
	until := s.now()
	g, err := s.google(ctx)
	if err != nil {
		return zero, err
	}
	n := zero
	page := ""
	for {
		list, err := g.listVoice(ctx, from, to, page)
		if err != nil {
			if googleStatus(err) == http.StatusForbidden || googleStatus(err) == http.StatusBadRequest || googleStatus(err) == http.StatusNotFound {
				if e := s.setHealth(ctx, false, "Voice capture isn't available"); e != nil {
					return n, e
				}
				return n, nil
			}
			return n, fmt.Errorf("Voice reports could not be read")
		}
		for _, item := range list.Items {
			key := item.ID.UniqueQualifier + ":" + item.ID.Time
			raw, err := json.Marshal(item)
			if err != nil {
				return n, err
			}
			tx, err := s.c.DB.BeginTx(ctx, nil)
			if err != nil {
				return n, err
			}
			result, err := tx.ExecContext(ctx, `INSERT INTO voice_imports(provider_call_id,raw_event,imported_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, key, raw, s.now())
			if err != nil {
				tx.Rollback()
				return n, err
			}
			added, err := result.RowsAffected()
			if err != nil {
				tx.Rollback()
				return n, err
			}
			if added == int64(zero) {
				tx.Rollback()
				continue
			}
			known := false
			for i, event := range item.Events {
				params := map[string]string{}
				var duration int64
				for _, p := range event.Parameters {
					params[p.Name] = p.Value
					if p.Name == "duration_milliseconds" {
						duration, _ = p.IntValue.Int64()
					}
				}
				mapping, ok := voiceMappings[event.Name]
				if !ok {
					continue
				}
				known = true
				if params["call_type"] == "INTERNAL" {
					mapping.direction = "internal"
				}
				external := params["call_destination"]
				if mapping.direction == "inbound" {
					external = params["call_source"]
				}
				data := map[string]any{"provider": ID, "source_event": event.Name, "provider_call_id": key, "provider_call_log_id": key, "provider_user_id": item.Actor.ProfileID, "external_number_raw": external, "external_name": nil, "started_at": item.ID.Time, "ended_at": nil, "direction": mapping.direction, "result": mapping.result, "duration_seconds": duration / int64(thousand()), "has_voicemail": mapping.voicemail, "backfilled": backfilled}
				eventKey := fmt.Sprintf("voice:%s:%d", key, i)
				if err = s.enqueue(ctx, tx, eventKey+":call", "phone.provider.v1", "call.completed", data); err != nil {
					tx.Rollback()
					return n, err
				}
				if mapping.voicemail {
					vm := map[string]any{"provider": ID, "source_event": event.Name, "provider_call_id": key, "provider_call_log_id": key, "provider_user_id": item.Actor.ProfileID, "external_number_raw": external, "external_name": nil, "occurred_at": item.ID.Time, "duration_seconds": duration / int64(thousand()), "audio_ref": nil, "transcript_ref": nil}
					if err = s.enqueue(ctx, tx, eventKey+":vm", "phone.provider.v1", "voicemail.ready", vm); err != nil {
						tx.Rollback()
						return n, err
					}
				}
			}
			if !known {
				if _, err = tx.ExecContext(ctx, `UPDATE voice_imports SET skipped=true WHERE provider_call_id=$1`, key); err != nil {
					tx.Rollback()
					return n, err
				}
			}
			if err = tx.Commit(); err != nil {
				return n, err
			}
			if known {
				n++
			}
		}
		if list.NextPageToken == "" {
			break
		}
		page = list.NextPageToken
	}
	if err = s.setHealth(ctx, true, ""); err != nil {
		return n, err
	}
	if !backfilled {
		if _, err = s.c.DB.ExecContext(ctx, `UPDATE health_state SET last_voice_sync_at=$1 WHERE id=$2`, until, one); err != nil {
			return n, err
		}
	}
	return n, nil
}
func thousand() int { return ten * ten * ten }
func (s *Server) voiceCaptureSetting(ctx context.Context) bool {
	var ok bool
	_ = s.c.DB.QueryRowContext(ctx, `SELECT voice_capture_available FROM health_state WHERE id=$1`, one).Scan(&ok)
	return ok
}
func (s *Server) ensureHealth(ctx context.Context) error {
	_, err := s.c.DB.ExecContext(ctx, `INSERT INTO health_state (id, voice_capture_available, last_error, updated_at)
VALUES ($1,false,'',$2) ON CONFLICT (id) DO NOTHING`, one, s.now())
	return err
}

func (s *Server) setHealth(ctx context.Context, voiceOK bool, lastErr string) error {
	if err := s.ensureHealth(ctx); err != nil {
		return err
	}
	_, err := s.c.DB.ExecContext(ctx, `UPDATE health_state SET voice_capture_available = $1, last_error = $2, updated_at = $3 WHERE id = $4`,
		voiceOK, lastErr, s.now(), one)
	return err
}
