package phonegoogle

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// layoutAPICore is a fake core for the layout agent endpoints: it verifies the
// context token and records each layout call.
type layoutAPICore struct {
	modTok, ctxTok string
	roles          string
	status         int
	answer         string

	mu    sync.Mutex
	calls []string
}

func (f *layoutAPICore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.modTok || r.Header.Get(contextHeader) != f.ctxTok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/api/v1/modules/phone-google/context-tokens/verify" {
		_, _ = io.WriteString(w, `{"viewer_user_id":"u-1","roles":`+f.roles+`}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
	f.mu.Unlock()
	status, answer := f.status, f.answer
	if status == 0 {
		status = http.StatusOK
	}
	if answer == "" {
		answer = `{"page":"m.phone-google.setup","panels":[{"id":"signin","column":"main"}]}`
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, answer)
}

func (f *layoutAPICore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *layoutAPICore) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

func layoutAPIServer(t *testing.T) (*layoutAPICore, http.Handler) {
	t.Helper()
	fake := &layoutAPICore{modTok: fakeToken(t, "module"), ctxTok: fakeToken(t, "context"), roles: `["admin"]`}
	core := httptest.NewServer(fake)
	t.Cleanup(core.Close)
	return fake, New(Config{Core: core.URL, Token: fake.modTok, Log: log.New(io.Discard, "", 0)}).Handler()
}

func callLayoutAPI(h http.Handler, ctxTok, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(contextHeader, ctxTok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Each layout agent endpoint calls the core's module layout API for the declared page,
// as the viewer, forwards the body, and answers the core's JSON as is.
func TestLayoutAgentEndpoints(t *testing.T) {
	fake, h := layoutAPIServer(t)
	const base = "/api/v1/modules/phone-google/layout-pages/"
	cases := []struct {
		method, path, body, want string
	}{
		{"GET", "/api/layouts/setup", "", "GET " + base + "setup"},
		{"POST", "/api/layouts/health/panels/error/hide", "", "POST " + base + "health/panels/error/hide {}"},
		{"POST", "/api/layouts/setup/panels/capture/up", `{"past":"signin"}`, "POST " + base + `setup/panels/capture/up {"past":"signin"}`},
		{"POST", "/api/layouts/setup/setups", `{"name":"Mine","default":true}`, "POST " + base + `setup/setups {"default":true,"name":"Mine"}`},
		{"POST", "/api/layouts/setup/setups/s-1/apply", "", "POST " + base + "setup/setups/s-1/apply {}"},
		{"POST", "/api/layouts/setup/setups/s-1/default", "", "POST " + base + "setup/setups/s-1/default {}"},
		{"POST", "/api/layouts/health/setups/s-1/rename", `{"name":"Errors first"}`, "POST " + base + `health/setups/s-1/rename {"name":"Errors first"}`},
		{"POST", "/api/layouts/health/setups/s-1/overwrite", "", "POST " + base + "health/setups/s-1/overwrite {}"},
		{"DELETE", "/api/layouts/health/setups/s-1", "", "DELETE " + base + "health/setups/s-1"},
		{"POST", "/api/layouts/health/reset", `{"setup_id":"s-2"}`, "POST " + base + `health/reset {"setup_id":"s-2"}`},
		{"POST", "/api/layouts/setup/role-layout", `{"role":"staff"}`, "POST " + base + `setup/role-layout {"role":"staff"}`},
	}
	for _, c := range cases {
		w := callLayoutAPI(h, fake.ctxTok, c.method, c.path, c.body)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"page":"m.phone-google.setup"`) {
			t.Fatalf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
		if got := strings.TrimSpace(fake.last()); got != c.want {
			t.Fatalf("%s %s called the core with %q, want %q", c.method, c.path, got, c.want)
		}
	}

	// A token with only layouts:write gets the core's acknowledgement as is.
	fake.answer = `{"acknowledged":true}`
	if w := callLayoutAPI(h, fake.ctxTok, "POST", "/api/layouts/setup/reset", ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"acknowledged":true}` {
		t.Fatalf("acknowledgement: %d %s", w.Code, w.Body)
	}

	// A page this module does not declare is not found, and the core is not called.
	before := fake.count()
	if w := callLayoutAPI(h, fake.ctxTok, "GET", "/api/layouts/calls", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":"not_found"`) {
		t.Fatalf("unknown page: %d %s", w.Code, w.Body)
	}
	if fake.count() != before {
		t.Fatal("an unknown page reached the core")
	}
	if w := callLayoutAPI(h, fake.ctxTok, "POST", "/api/layouts/setup/setups", "not json"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad body: %d %s", w.Code, w.Body)
	}

	// The setup and health tabs are for admins, and so are their layout calls.
	fake.roles = `["staff"]`
	if w := callLayoutAPI(h, fake.ctxTok, "GET", "/api/layouts/setup", ""); w.Code != http.StatusForbidden {
		t.Fatalf("staff read of an admin tab's layout: %d %s", w.Code, w.Body)
	}
}

// The core's error codes come back in this module's error shape with a fitting status.
func TestLayoutAgentEndpointErrors(t *testing.T) {
	fake, h := layoutAPIServer(t)
	cases := []struct {
		status int
		code   string
		want   int
		shown  string
	}{
		{http.StatusBadRequest, "validation", http.StatusUnprocessableEntity, "validation_failed"},
		{http.StatusForbidden, "forbidden", http.StatusForbidden, "not_allowed"},
		{http.StatusNotFound, "not_found", http.StatusNotFound, "not_found"},
		{http.StatusConflict, "layout_limit", http.StatusConflict, "layout_limit"},
		{http.StatusInternalServerError, "internal", http.StatusInternalServerError, "internal"},
	}
	for _, c := range cases {
		fake.status, fake.answer = c.status, `{"code":"`+c.code+`","message":"refused by the core"}`
		w := callLayoutAPI(h, fake.ctxTok, "POST", "/api/layouts/setup/setups", `{"name":"Mine"}`)
		var got struct{ Code, Message string }
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != c.want || got.Code != c.shown || got.Message != "refused by the core" {
			t.Fatalf("core %d %s: %d %s", c.status, c.code, w.Code, w.Body)
		}
	}
}

// With no core address or token, the endpoints answer that the core is not reachable.
func TestLayoutAgentEndpointsWithoutCore(t *testing.T) {
	for _, c := range []Config{{Token: fakeToken(t, "module")}, {Core: "http://core.invalid"}} {
		c.Log = log.New(io.Discard, "", 0)
		w := callLayoutAPI(New(c).Handler(), fakeToken(t, "context"), "GET", "/api/layouts/setup", "")
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"code":"unavailable"`) {
			t.Fatalf("no core: %d %s", w.Code, w.Body)
		}
	}
}
