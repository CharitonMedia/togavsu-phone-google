package acceptance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func (k *kit) rawGet(path, token string) *httptest.ResponseRecorder {
	k.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("X-Togavsu-Context-Token", token)
	}
	rec := httptest.NewRecorder()
	k.handler.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Message == "" {
		t.Fatalf("refusal is not the JSON error shape: %d %s", rec.Code, rec.Body)
	}
	return out.Code
}

// GET /api/setup returns what the setup tab shows, to admins only.
func TestAPISetupMatchesSetupTab(t *testing.T) {
	k := newKit(t)
	k.setSetting("auth_mode", "oauth")
	k.setSetting("calendar_id", "testcounty-calendar")

	r := k.moduleDo("GET", "/api/setup", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", r.Code, r.Body)
	}
	var got struct {
		AuthMode           string   `json:"auth_mode"`
		CalendarID         string   `json:"calendar_id"`
		Scopes             []string `json:"scopes"`
		ClickToCallExample string   `json:"click_to_call_example"`
	}
	if err := json.Unmarshal([]byte(r.Body), &got); err != nil {
		t.Fatal(err)
	}
	if got.AuthMode != "oauth" || got.CalendarID != "testcounty-calendar" {
		t.Fatalf("setup values: %+v", got)
	}
	if strings.Join(got.Scopes, " ") != phonegoogle.GoogleScopes {
		t.Fatalf("scopes: %v", got.Scopes)
	}
	if !strings.HasPrefix(got.ClickToCallExample, "https://voice.google.com/") {
		t.Fatalf("click-to-call example: %s", got.ClickToCallExample)
	}
	page := k.Tab(coretest.Admin, phonegoogle.ID, "setup", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "testcounty-calendar") || !strings.Contains(page.Body, "oauth") {
		t.Fatalf("setup tab: %d %s", page.Code, page.Body)
	}

	if rec := k.rawGet("/api/setup", ""); rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Fatalf("missing token: %d %s", rec.Code, rec.Body)
	}
	if rec := k.rawGet("/api/setup", "not-a-real-context-token"); rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Fatalf("invalid token: %d %s", rec.Code, rec.Body)
	}
	for _, role := range []string{coretest.Attorney, coretest.Staff, coretest.Accountant, coretest.ClientRole} {
		rec := k.rawGet("/api/setup", k.ContextFor(role, phonegoogle.ID, ""))
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_allowed" {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body)
		}
	}
}

// GET /api/health returns the last Voice sync and Meet event times the health tab shows.
func TestAPIHealthMatchesHealthTab(t *testing.T) {
	k := newKit(t)
	var before map[string]any
	r := k.moduleDo("GET", "/api/health", nil)
	if r.Code != http.StatusOK || json.Unmarshal([]byte(r.Body), &before) != nil {
		t.Fatalf("health: %d %s", r.Code, r.Body)
	}
	for _, key := range []string{"last_voice_sync_at", "last_meet_event_at"} {
		v, ok := before[key]
		if !ok || v != nil {
			t.Fatalf("%s before any sync: %v (present %v)", key, v, ok)
		}
	}
	page := k.Tab(coretest.Admin, phonegoogle.ID, "health", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Last Voice sync: never") {
		t.Fatalf("health tab: %d %s", page.Code, page.Body)
	}

	k.fake.PutVoice(googlefake.VoiceActivity{
		ID: "voice-parity", Actor: "jordan.testwell@example.com", EventName: "call_placed",
		Time: time.Now().UTC().Format(time.RFC3339), Source: "+15555550111", Dest: "+15555550123", Duration: 60000,
	})
	if sync := k.moduleDo("POST", "/api/voice/sync", nil); sync.Code != http.StatusOK {
		t.Fatalf("voice sync: %d %s", sync.Code, sync.Body)
	}
	var after struct {
		LastVoiceSyncAt *time.Time `json:"last_voice_sync_at"`
	}
	r = k.moduleDo("GET", "/api/health", nil)
	if r.Code != http.StatusOK || json.Unmarshal([]byte(r.Body), &after) != nil || after.LastVoiceSyncAt == nil {
		t.Fatalf("health after sync: %d %s", r.Code, r.Body)
	}
	page = k.Tab(coretest.Admin, phonegoogle.ID, "health", "")
	if !strings.Contains(page.Body, "Last Voice sync: "+after.LastVoiceSyncAt.UTC().Format(time.RFC3339)) {
		t.Fatalf("health tab does not show the API's sync time %s: %s", after.LastVoiceSyncAt, page.Body)
	}

	if rec := k.rawGet("/api/health", ""); rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Fatalf("missing token: %d %s", rec.Code, rec.Body)
	}
	if rec := k.rawGet("/api/health", k.ContextFor(coretest.Staff, phonegoogle.ID, "")); rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_allowed" {
		t.Fatalf("staff: %d %s", rec.Code, rec.Body)
	}
}
