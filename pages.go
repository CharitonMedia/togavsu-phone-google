package phonegoogle

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func parseTemplates() (*template.Template, error) {
	t := template.New("pages")
	err := fs.WalkDir(pagesFS, "pages", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		b, err := pagesFS.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = t.Parse(string(b))
		return err
	})
	return t, err
}

func (s *Server) pageSetup(w http.ResponseWriter, r *http.Request) {
	s.render(w, "setup", s.setupPageData(r))
}

// pageSubscription is the setup tab's form action. It verifies the settings, records
// the result, and answers with the setup tab showing that result — never raw JSON or
// a provider body. Settings the firm must fix answer 422 and an unreachable Google
// answers 502, in both cases the setup tab in plain words.
func (s *Server) pageSubscription(w http.ResponseWriter, r *http.Request) {
	code := http.StatusOK
	var v *subscriptionValidationError
	err := s.runSubscription(r.Context())
	switch {
	case err == nil:
	case errors.As(err, &v):
		code = http.StatusUnprocessableEntity
	default:
		code = http.StatusBadGateway
	}
	s.renderWithStatus(w, "setup", s.setupPageData(r), code)
}

// setupPageData is what the setup tab draws: the sign-in values, the scopes and the
// Meet subscription verification state, in the viewer's layout.
func (s *Server) setupPageData(r *http.Request) map[string]any {
	ctx := r.Context()
	token := viewerToken(r)
	info := s.setupInfo(ctx)
	return s.withLayout(r, "setup", map[string]any{
		"Title":              "Google setup",
		"SubscriptionAction": Prefix + "/setup/subscription?" + url.Values{"context": {token}}.Encode(),
		"CSRF":               r.Header.Get(modulekit.FrameSessionCSRFHeader),
		"Scopes":             info.Scopes,
		"AuthMode":           info.AuthMode,
		"CalendarID":         info.CalendarID,
		"ClickToCallExample": info.ClickToCallExample,
		"Subscription":       info.Subscription,
	})
}

// setupView is what the setup tab shows; GET /api/setup returns the same values.
type setupView struct {
	AuthMode           string            `json:"auth_mode"`
	CalendarID         string            `json:"calendar_id"`
	Scopes             []string          `json:"scopes"`
	ClickToCallExample string            `json:"click_to_call_example"`
	Subscription       subscriptionState `json:"subscription"`
}

func (s *Server) setupInfo(ctx context.Context) setupView {
	values, _ := s.settings(ctx)
	return setupView{
		AuthMode:           values["auth_mode"],
		CalendarID:         values["calendar_id"],
		Scopes:             strings.Fields(GoogleScopes),
		ClickToCallExample: clickToCallURL("+15555550100"),
		Subscription:       s.subscriptionStateFor(ctx, values),
	}
}

func (s *Server) apiSetup(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.setupInfo(r.Context()))
}

func (s *Server) pageHealth(w http.ResponseWriter, r *http.Request) {
	h := s.healthInfo(r)
	lastVoice, lastMeet := "never", "never"
	if h.LastVoiceSyncAt != nil {
		lastVoice = h.LastVoiceSyncAt.Format(time.RFC3339)
	}
	if h.LastMeetEventAt != nil {
		lastMeet = h.LastMeetEventAt.Format(time.RFC3339)
	}
	s.render(w, "health", s.withLayout(r, "health", map[string]any{
		"Title":                 "Google health",
		"VoiceCaptureAvailable": h.VoiceCaptureAvailable,
		"LastVoiceSync":         lastVoice,
		"LastMeetEvent":         lastMeet,
		"LastError":             h.LastError,
		"FailedEvents":          h.FailedEvents,
		"SkippedVoiceImports":   h.SkippedVoiceImports,
		"MeetSubscription":      h.MeetSubscription,
	}))
}

// healthView is what the health tab shows; GET /api/health returns the same values.
// The Meet subscription state is named apart from the Voice capture state, so the
// two are never confused.
type healthView struct {
	VoiceCaptureAvailable bool       `json:"voice_capture_available"`
	Message               string     `json:"message"`
	LastError             string     `json:"last_error"`
	ClickToCall           bool       `json:"click_to_call"`
	FailedEvents          int        `json:"failed_events"`
	SkippedVoiceImports   int        `json:"skipped_voice_imports"`
	LastVoiceSyncAt       *time.Time `json:"last_voice_sync_at"`
	LastMeetEventAt       *time.Time `json:"last_meet_event_at"`
	MeetSubscription      string     `json:"meet_subscription"`
}

func (s *Server) healthInfo(r *http.Request) healthView {
	_ = s.ensureHealth(r.Context())
	h := healthView{ClickToCall: true}
	var lastVoice, lastMeet sql.NullTime
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT voice_capture_available, last_voice_sync_at, last_meet_event_at, last_error FROM health_state WHERE id = $1`, one).
		Scan(&h.VoiceCaptureAvailable, &lastVoice, &lastMeet, &h.LastError)
	if lastVoice.Valid {
		t := lastVoice.Time.UTC()
		h.LastVoiceSyncAt = &t
	}
	if lastMeet.Valid {
		t := lastMeet.Time.UTC()
		h.LastMeetEventAt = &t
	}
	h.Message = "Voice capture is available"
	if !h.VoiceCaptureAvailable {
		h.Message = "Voice capture isn't available"
	}
	h.FailedEvents = s.healthCount(r, `SELECT count(*) FROM event_outbox WHERE failed`)
	h.SkippedVoiceImports = s.healthCount(r, `SELECT count(*) FROM voice_imports WHERE skipped`)
	h.MeetSubscription = s.meetSubscriptionLabel(r.Context())
	return h
}

// meetSubscriptionLabel names the Meet subscription verification in the health tab's
// own words, kept apart from the Voice capture state. When the live settings differ
// from what was last verified, it reports "not verified yet".
func (s *Server) meetSubscriptionLabel(ctx context.Context) string {
	if s.c.DB == nil {
		return "not verified yet"
	}
	var status, savedTopic, savedTargets string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT status,topic,raw_targets FROM subscription_setup_state WHERE id=$1`, one).Scan(&status, &savedTopic, &savedTargets); err != nil {
		return "not verified yet"
	}
	values, err := s.settings(ctx)
	if err != nil {
		return "not verified yet"
	}
	if savedTopic != strings.TrimSpace(values[topicSetting]) || savedTargets != strings.TrimSpace(values[targetsSetting]) {
		return "not verified yet"
	}
	switch status {
	case subscriptionVerified:
		return "verified"
	case subscriptionIncomplete, subscriptionInvalid:
		return "needs setup on the Google setup tab"
	case subscriptionUnavailable:
		return "Google could not be reached"
	default:
		return "not verified yet"
	}
}

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
	s.renderWithStatus(w, name, data, http.StatusOK)
}

// renderWithStatus draws a page with the given status, for form answers that carry a
// result the firm must see: 200 on success, 422 on settings to fix, 502 on a failed
// Google call — always as the page, never as raw JSON.
func (s *Server) renderWithStatus(w http.ResponseWriter, name string, data map[string]any, code int) {
	t := s.templates
	if s.templateErr != nil {
		http.Error(w, "template", http.StatusInternalServerError)
		return
	}
	var body strings.Builder
	if err := t.ExecuteTemplate(&body, name, data); err != nil {
		http.Error(w, "template", http.StatusInternalServerError)
		return
	}
	data["Body"] = template.HTML(body.String())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = t.ExecuteTemplate(w, "layout", data)
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	b, err := pagesFS.ReadFile("pages/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(name, ".css") {
		w.Header().Set("Content-Type", "text/css")
	}
	_, _ = w.Write(b)
}

func clickToCallURL(e164 string) string {
	// Google Voice click-to-call deep link. Opens in the browser; no softphone embed.
	q := url.QueryEscape(e164)
	return "https://voice.google.com/u/0/calls?a=nc," + q
}

func (s *Server) apiClickToCall(w http.ResponseWriter, r *http.Request) {
	num := strings.TrimSpace(r.URL.Query().Get("to"))
	if !e164Pattern.MatchString(num) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "to is required (E.164)"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":     clickToCallURL(num),
		"to_e164": num,
	})
}

func (s *Server) apiHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.healthInfo(r))
}

var e164Pattern = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

func (s *Server) healthCount(r *http.Request, query string) int {
	var n int
	_ = s.c.DB.QueryRowContext(r.Context(), query).Scan(&n)
	return n
}
