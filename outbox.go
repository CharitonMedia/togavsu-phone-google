package phonegoogle

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (s *Server) enqueue(ctx context.Context, tx *sql.Tx, key, contract, action string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO event_outbox(event_key,contract,action,payload,created_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, key, contract, action, raw, s.now())
	return err
}
func (s *Server) flushOutbox(ctx context.Context) error {
	// Snapshot keys so each pending row is attempted at most once this cycle.
	rows, err := s.c.DB.QueryContext(ctx, `SELECT event_key FROM event_outbox WHERE NOT sent AND NOT failed ORDER BY created_at,event_key`)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var firstErr error
	for _, key := range keys {
		if err := s.deliverOutbox(ctx, key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
func (s *Server) deliverOutbox(ctx context.Context, key string) error {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var contract, action, eventID string
	var occurredAt time.Time
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT contract,action,payload,event_id,created_at FROM event_outbox WHERE event_key=$1 AND NOT sent AND NOT failed FOR UPDATE SKIP LOCKED`, key).Scan(&contract, &action, &raw, &eventID, &occurredAt)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var data map[string]any
	status := zero
	failed := false
	if json.Unmarshal(raw, &data) != nil {
		err = fmt.Errorf("stored event is unreadable")
		failed = true
	} else {
		status, err = s.pushContractEvent(ctx, contract, action, eventID, occurredAt, data)
		failed = status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusTooManyRequests
	}
	lastError := ""
	if err != nil {
		lastError = "Contract event delivery failed"
	}
	if _, saveErr := tx.ExecContext(ctx, `UPDATE event_outbox SET sent=$1,attempts=attempts+1,last_error=$2,failed=$3 WHERE event_key=$4`, err == nil, lastError, failed, key); saveErr != nil {
		return saveErr
	}
	if saveErr := tx.Commit(); saveErr != nil {
		return saveErr
	}
	return err
}
func (s *Server) pushContractEvent(ctx context.Context, contract, action, eventID string, occurredAt time.Time, data map[string]any) (int, error) {
	event := strings.TrimPrefix(action, contract+".")
	payload := map[string]any{
		"contract": contract, "event": event, "event_id": eventID,
		"occurred_at": occurredAt.UTC().Format(time.RFC3339), "data": data,
	}
	consumer := s.setting(ctx, "phone_consumer_id")
	if consumer == "" {
		return zero, fmt.Errorf("Phone consumer setting is unavailable")
	}
	return s.api(ctx, http.MethodPost, "/api/v1/modules/contracts/"+contract+"/events", "", map[string]any{
		"id": eventID, "contract": contract, "consumer_id": consumer,
		"occurred_at": occurredAt.UTC().Format(time.RFC3339),
		"action":      contract + "." + event, "payload": payload,
	}, nil)
}
