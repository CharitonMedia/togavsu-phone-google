package phonegoogle

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxEventBytes)))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	skew := s.c.SkewSeconds
	if skew < one {
		skew = webhookSkewSeconds
	}
	if err := modulekit.VerifyWebhookHeaders(s.c.WebhookSecret, r.Header, body, s.now(), secondsDuration(skew)); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "bad_signature", "message": "the event signature does not verify"})
		return
	}
	var ev struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the event is not readable"})
		return
	}
	res, err := s.c.DB.ExecContext(r.Context(), `INSERT INTO received_events (event_id, source, received_at) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
		ev.ID, "core:"+ev.Action, s.now())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not record event"})
		return
	}
	n, _ := res.RowsAffected()
	writeJSON(w, http.StatusOK, map[string]any{"handled": n > int64(zero)})
}
