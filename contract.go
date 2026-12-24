package phonegoogle

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

type contractEnvelope struct {
	RequestID string          `json:"request_id"`
	Input     json.RawMessage `json:"input"`
}

func (s *Server) contract(w http.ResponseWriter, r *http.Request, contract, operation string, fn func(ctx context.Context, in json.RawMessage) (any, *contractErr)) {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxContractBodyBytes)))
	if err != nil {
		writeContractErr(w, "invalid_input", "unreadable body")
		return
	}
	skew := s.c.SkewSeconds
	if skew < one {
		skew = webhookSkewSeconds
	}
	if err := modulekit.VerifyWebhookHeaders(s.c.WebhookSecret, r.Header, body, s.now(), secondsDuration(skew)); err != nil {
		writeContractErr(w, "not_allowed", "the contract signature does not verify")
		return
	}
	var env contractEnvelope
	if err := json.Unmarshal(body, &env); err != nil || env.RequestID == "" {
		writeContractErr(w, "invalid_input", "request_id and input are required")
		return
	}
	tx, err := s.c.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeContractErr(w, "unavailable", "Could not claim request")
		return
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(r.Context(), `INSERT INTO contract_results(request_id,contract,operation,result_json,created_at) VALUES($1,$2,$3,'{}',$4) ON CONFLICT DO NOTHING`, env.RequestID, contract, operation, s.now())
	if err != nil {
		writeContractErr(w, "unavailable", "Could not claim request")
		return
	}
	var raw []byte
	var savedContract, savedOperation string
	if tx.QueryRowContext(r.Context(), `SELECT result_json,contract,operation FROM contract_results WHERE request_id=$1 FOR UPDATE`, env.RequestID).Scan(&raw, &savedContract, &savedOperation) != nil {
		writeContractErr(w, "unavailable", "Could not read request")
		return
	}
	if savedContract != contract || savedOperation != operation {
		writeContractErr(w, "invalid_input", "request_id belongs to another operation")
		return
	}
	if string(raw) != "{}" {
		var cached map[string]any
		if json.Unmarshal(raw, &cached) != nil {
			writeContractErr(w, "unavailable", "Could not read request")
			return
		}
		writeJSON(w, http.StatusOK, cached)
		return
	}
	result, cerr := fn(r.Context(), env.Input)
	out := map[string]any{"ok": true, "result": result}
	if cerr != nil {
		out = map[string]any{"ok": false, "error": map[string]string{"code": cerr.Code, "message": cerr.Message}}
		if cerr.Code != "invalid_input" && cerr.Code != "not_found" && cerr.Code != "unsupported" {
			writeJSON(w, http.StatusOK, out)
			return
		}
	}
	if err = s.saveContractResult(r.Context(), tx, env.RequestID, out); err != nil {
		writeContractErr(w, "unavailable", "Could not save request result")
		return
	}
	if tx.Commit() != nil {
		writeContractErr(w, "unavailable", "Could not save request result")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type contractErr struct{ Code, Message string }

func writeContractErr(w http.ResponseWriter, code, msg string) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": map[string]string{"code": code, "message": msg}})
}

func (s *Server) saveContractResult(ctx context.Context, tx *sql.Tx, id string, out map[string]any) error {
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE contract_results SET result_json=$1 WHERE request_id=$2`, raw, id)
	return err
}

func (s *Server) softphone(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "softphone", func(ctx context.Context, in json.RawMessage) (any, *contractErr) {
		return nil, &contractErr{Code: "unsupported", Message: "Google offers no embeddable softphone to third parties"}
	})
}

func (s *Server) placeCall(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "place_call", func(ctx context.Context, in json.RawMessage) (any, *contractErr) {
		var req struct {
			To string `json:"to_e164"`
		}
		if json.Unmarshal(in, &req) != nil || !e164Pattern.MatchString(req.To) {
			return nil, &contractErr{Code: "invalid_input", Message: "to_e164 must be an E.164 number"}
		}
		// Google places no call for another product. The person's browser opens Google Voice
		// with the number filled in, so the call is not yet accepted.
		return map[string]any{"accepted": false, "open_url": clickToCallURL(req.To)}, nil
	})
}

func (s *Server) phoneStaffMapping(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "staff_mapping", s.staffMappingResult)
}

func (s *Server) meetingsStaffMapping(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "meetings.provider.v1", "staff_mapping", s.staffMappingResult)
}

func (s *Server) staffMappingResult(ctx context.Context, in json.RawMessage) (any, *contractErr) {
	g, err := s.google(ctx)
	if err != nil {
		return nil, &contractErr{Code: "unavailable", Message: "Google Directory is not reachable"}
	}
	list, err := g.listUsers(ctx)
	if err != nil {
		return nil, &contractErr{Code: "unavailable", Message: "Google Directory is not reachable"}
	}
	users := make([]map[string]string, 0, len(list.Users))
	for _, u := range list.Users {
		users = append(users, map[string]string{
			"provider_user_id": u.ID,
			"email":            u.PrimaryEmail,
			"display_name":     u.Name.FullName,
		})
	}
	return map[string]any{"users": users}, nil
}

func (s *Server) createMeetingLink(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "meetings.provider.v1", "create_meeting_link", func(ctx context.Context, in json.RawMessage) (any, *contractErr) {
		var req struct {
			CalendarEventID    string `json:"calendar_event_id"`
			Topic              string `json:"topic"`
			Start              string `json:"start"`
			DurationMinutes    int    `json:"duration_minutes"`
			HostProviderUserID string `json:"host_provider_user_id"`
		}
		if err := json.Unmarshal(in, &req); err != nil || req.CalendarEventID == "" || req.Start == "" {
			return nil, &contractErr{Code: "invalid_input", Message: "calendar_event_id, topic and start are required"}
		}
		googleEventID := strings.ToLower(strings.ReplaceAll(req.CalendarEventID, "-", ""))
		_, idErr := hex.DecodeString(googleEventID)
		start, startErr := time.Parse(time.RFC3339, req.Start)
		if idErr != nil || len(googleEventID) != uuidHexLength || startErr != nil {
			return nil, &contractErr{Code: "invalid_input", Message: "calendar_event_id must be a UUID and start must be RFC 3339"}
		}
		if req.DurationMinutes < one {
			req.DurationMinutes, _ = strconv.Atoi(s.setting(ctx, "default_meeting_minutes"))
			if req.DurationMinutes < one {
				return nil, &contractErr{Code: "unavailable", Message: "Meeting duration setting is invalid"}
			}
		}
		g, err := s.google(ctx)
		if err != nil {
			return nil, &contractErr{Code: "unavailable", Message: "Google Calendar is not reachable"}
		}
		join, meetingID, err := g.createMeetOnCalendar(ctx, googleEventID, req.Topic, req.Start, req.DurationMinutes)
		if err != nil {
			return nil, &contractErr{Code: "unavailable", Message: "could not write Meet conference data"}
		}
		_, err = s.c.DB.ExecContext(ctx, `INSERT INTO meetings (provider_meeting_id, calendar_event_id, google_event_id, join_url, topic, host_provider_user_id, created_at, scheduled_start_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (provider_meeting_id) DO UPDATE SET join_url = EXCLUDED.join_url, topic = EXCLUDED.topic, host_provider_user_id=EXCLUDED.host_provider_user_id, scheduled_start_at=EXCLUDED.scheduled_start_at`,
			meetingID, req.CalendarEventID, googleEventID, join, req.Topic, req.HostProviderUserID, s.now(), start)
		if err != nil {
			return nil, &contractErr{Code: "unavailable", Message: "Meeting could not be saved"}
		}
		return map[string]any{"join_url": join, "provider_meeting_id": meetingID}, nil
	})
}

func (s *Server) phoneArtifact(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "artifact", s.artifactResult)
}
func (s *Server) meetingsArtifact(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "meetings.provider.v1", "artifact", s.artifactResult)
}

func (s *Server) artifactResult(ctx context.Context, in json.RawMessage) (any, *contractErr) {
	var req struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(in, &req); err != nil || req.Ref == "" {
		return nil, &contractErr{Code: "invalid_input", Message: "ref is required"}
	}
	var contentType string
	var body []byte
	var drive sql.NullString
	err := s.c.DB.QueryRowContext(ctx, `SELECT content_type, body,drive_file_id FROM artifacts WHERE ref = $1`, req.Ref).Scan(&contentType, &body, &drive)
	if err == sql.ErrNoRows {
		return nil, &contractErr{Code: "not_found", Message: "artifact is gone"}
	}
	if err != nil {
		return nil, &contractErr{Code: "unavailable", Message: "artifact could not be read"}
	}
	if drive.Valid {
		g, e := s.google(ctx)
		if e != nil {
			return nil, &contractErr{Code: "unavailable", Message: "Recording could not be fetched"}
		}
		path := "/drive/v3/files/" + url.PathEscape(strings.TrimPrefix(drive.String, "files/"))
		var meta struct {
			Size string `json:"size"`
		}
		if e = g.do(ctx, http.MethodGet, path+"?fields=size", nil, &meta); e != nil {
			return nil, recordingError(e)
		}
		size, e := strconv.ParseInt(meta.Size, ten, sixty+four)
		if e != nil || size < int64(zero) || size == math.MaxInt64 {
			return nil, &contractErr{Code: "unavailable", Message: "Recording size could not be read"}
		}
		limit, limitErr := s.contractByteLimit(ctx)
		if limitErr != nil {
			return nil, &contractErr{Code: "unavailable", Message: "Recording byte limit could not be read"}
		}
		// Account for base64 and the exact response envelope before downloading.
		if artifactResponseSize(size, contentType) > limit {
			return nil, &contractErr{Code: "too_large", Message: "Recording exceeds the contract byte limit"}
		}
		resp, e := g.request(ctx, http.MethodGet, path+"?alt=media", nil)
		if e != nil {
			return nil, recordingError(e)
		}
		defer resp.Body.Close()
		// Never read beyond the advertised file size plus a sentinel byte.
		body, e = io.ReadAll(io.LimitReader(resp.Body, size+int64(one)))
		if e != nil || int64(len(body)) != size {
			return nil, &contractErr{Code: "unavailable", Message: "Recording could not be read"}
		}

	}
	return map[string]any{
		"content_type": contentType,
		"bytes_base64": base64.StdEncoding.EncodeToString(body),
	}, nil
}

func (s *Server) phoneTranscript(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "transcript", s.transcriptResult)
}
func (s *Server) meetingsTranscript(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "meetings.provider.v1", "transcript", s.transcriptResult)
}

func (s *Server) transcriptResult(ctx context.Context, in json.RawMessage) (any, *contractErr) {
	var req struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(in, &req); err != nil || req.Ref == "" {
		return nil, &contractErr{Code: "invalid_input", Message: "ref is required"}
	}
	var contentType string
	var body []byte
	err := s.c.DB.QueryRowContext(ctx, `SELECT content_type, body FROM artifacts WHERE ref = $1`, req.Ref).Scan(&contentType, &body)
	if err == sql.ErrNoRows {
		return map[string]any{"available": false, "text": nil, "content_type": "text/plain", "reason": "not ready"}, nil
	}
	if err != nil {
		return nil, &contractErr{Code: "unavailable", Message: "transcript could not be read"}
	}
	if !strings.HasPrefix(contentType, "text/") {
		contentType = "text/plain"
	}
	return map[string]any{"available": true, "text": string(body), "content_type": contentType, "reason": nil}, nil
}

func (s *Server) meetingsSummary(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "meetings.provider.v1", "summary", func(ctx context.Context, in json.RawMessage) (any, *contractErr) {
		var req struct {
			Ref string `json:"ref"`
		}
		if err := json.Unmarshal(in, &req); err != nil || req.Ref == "" {
			return nil, &contractErr{Code: "invalid_input", Message: "ref is required"}
		}
		var body []byte
		err := s.c.DB.QueryRowContext(ctx, `SELECT body FROM artifacts WHERE ref = $1 AND kind = 'summary'`, req.Ref).Scan(&body)
		if err == sql.ErrNoRows {
			return map[string]any{"text": nil}, nil
		}
		if err != nil {
			return nil, &contractErr{Code: "unavailable", Message: "summary could not be read"}
		}
		return map[string]any{"text": string(body)}, nil
	})
}

func (s *Server) backfill(w http.ResponseWriter, r *http.Request) {
	s.contract(w, r, "phone.provider.v1", "backfill", func(ctx context.Context, in json.RawMessage) (any, *contractErr) {
		var req struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		if json.Unmarshal(in, &req) != nil {
			return nil, &contractErr{Code: "invalid_input", Message: "from and to must be RFC 3339 timestamps"}
		}
		from, e1 := time.Parse(time.RFC3339, req.From)
		to, e2 := time.Parse(time.RFC3339, req.To)
		if e1 != nil || e2 != nil || to.Before(from) {
			return nil, &contractErr{Code: "invalid_input", Message: "from and to must be ordered RFC 3339 timestamps"}
		}
		n, err := s.importVoiceRange(ctx, true, req.From, req.To)
		if err != nil {
			return nil, &contractErr{Code: "unavailable", Message: "Voice backfill failed"}
		}
		return map[string]any{"queued": n}, nil
	})
}

func (s *Server) contractByteLimit(ctx context.Context) (int64, error) {
	var out struct {
		Value string `json:"value"`
	}
	if _, err := s.api(ctx, http.MethodGet, "/api/v1/settings/modules.contract_call_max_bytes", "", nil, &out); err != nil {
		return int64(zero), err
	}
	limit, err := strconv.ParseInt(out.Value, ten, sixty+four)
	if err != nil || limit < int64(one) {
		return int64(zero), errors.New("Contract byte limit is invalid")
	}
	return limit, nil
}

const uuidHexLength = two * (ten + five + one)

func recordingError(err error) *contractErr {
	code := "unavailable"
	if googleStatus(err) == http.StatusNotFound || googleStatus(err) == http.StatusGone {
		code = "expired"
	}
	return &contractErr{Code: code, Message: "Recording is unavailable"}
}
func artifactResponseSize(size int64, contentType string) int64 {
	envelope, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"content_type": contentType, "bytes_base64": ""}})
	// Divide first to avoid overflow on an invalid, implausibly large Drive size.
	if size > (math.MaxInt64-int64(len(envelope))-int64(one))/int64(four)*int64(three)-int64(two) {
		return int64(math.MaxInt64)
	}
	return ((size+int64(two))/int64(three))*int64(four) + int64(len(envelope)) + int64(one)
}
