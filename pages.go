package phonegoogle

import (
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"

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
	ctx := r.Context()
	csrf, err := modulekit.IssuePublicCSRF()
	if err != nil {
		http.Error(w, "Setup could not be rendered", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: modulekit.PublicCSRFCookie, Value: csrf, Path: Prefix, SameSite: http.SameSiteStrictMode, HttpOnly: true, Secure: r.TLS != nil})
	token := r.Header.Get("X-Togavsu-Context-Token")
	if token == "" {
		token = r.URL.Query().Get("context")
	}
	data := map[string]any{
		"Title":              "Google setup",
		"SubscriptionAction": Prefix + "/setup/subscription?" + url.Values{"context": {token}}.Encode(),
		"CSRF":               csrf,
		"Scopes":             strings.Fields(GoogleScopes),
		"AuthMode":           s.setting(ctx, "auth_mode"),
		"CalendarID":         s.setting(ctx, "calendar_id"),
		"ClickToCallExample": clickToCallURL("+15555550100"),
	}
	s.render(w, "setup", data)
}

func (s *Server) pageHealth(w http.ResponseWriter, r *http.Request) {
	_ = s.ensureHealth(r.Context())
	var voiceOK bool
	var lastVoice, lastMeet, lastErr string
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT voice_capture_available, COALESCE(last_voice_sync_at::text,''), COALESCE(last_meet_event_at::text,''), last_error FROM health_state WHERE id = $1`, one).
		Scan(&voiceOK, &lastVoice, &lastMeet, &lastErr)
	if lastVoice == "" {
		lastVoice = "never"
	}
	if lastMeet == "" {
		lastMeet = "never"
	}
	s.render(w, "health", map[string]any{
		"Title":                 "Google health",
		"VoiceCaptureAvailable": voiceOK,
		"LastVoiceSync":         lastVoice,
		"LastMeetEvent":         lastMeet,
		"LastError":             lastErr,
		"FailedEvents":          s.healthCount(r, `SELECT count(*) FROM event_outbox WHERE failed`),
		"SkippedVoiceImports":   s.healthCount(r, `SELECT count(*) FROM voice_imports WHERE skipped`),
	})
}

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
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
	_ = s.ensureHealth(r.Context())
	var voiceOK bool
	var lastErr string
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT voice_capture_available, last_error FROM health_state WHERE id = $1`, one).Scan(&voiceOK, &lastErr)
	msg := "Voice capture is available"
	if !voiceOK {
		msg = "Voice capture isn't available"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"voice_capture_available": voiceOK,
		"message":                 msg,
		"last_error":              lastErr,
		"click_to_call":           true,
		"failed_events":           s.healthCount(r, `SELECT count(*) FROM event_outbox WHERE failed`),
		"skipped_voice_imports":   s.healthCount(r, `SELECT count(*) FROM voice_imports WHERE skipped`),
	})
}

var e164Pattern = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

func (s *Server) healthCount(r *http.Request, query string) int {
	var n int
	_ = s.c.DB.QueryRowContext(r.Context(), query).Scan(&n)
	return n
}
