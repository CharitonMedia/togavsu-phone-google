package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var (
	layoutPanelRe = regexp.MustCompile(`data-panel="([a-z-]+)"`)
	layoutBackRe  = regexp.MustCompile(`name="back" value="([^"]*)"`)
)

// drawnPanels is a screen's panel order: main column, "|", side column.
func drawnPanels(body string) string {
	main, side, _ := strings.Cut(body, `<div class="matter-side">`)
	ids := func(s string) string {
		var out []string
		for _, m := range layoutPanelRe.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	return ids(main) + "|" + ids(side)
}

// The Google setup and health tabs are arranged per person: Customize forms in the
// frame and agents through the core's layout API change the drawn order.
func TestGoogleScreensArranged(t *testing.T) {
	k := newKit(t)
	setupPage := modulekit.LayoutPageID(phonegoogle.ID, "setup")
	healthPage := modulekit.LayoutPageID(phonegoogle.ID, "health")
	if pages := k.Admin.Must(http.StatusOK, "GET", "/api/v1/layout-pages?limit=200", nil).Body; !strings.Contains(pages, `"id":"`+setupPage+`"`) || !strings.Contains(pages, `"id":"`+healthPage+`"`) {
		t.Fatalf("Google screens are not listed: %s", pages)
	}
	tok := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	open := func(path string) string {
		t.Helper()
		r := k.Admin.Do("GET", phonegoogle.Prefix+path+"&context="+url.QueryEscape(tok), nil)
		if r.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body)
		}
		return r.Body
	}
	body := open("/setup?x=1")
	if got := drawnPanels(body); got != "signin scopes calling capture|" || !strings.Contains(body, `class="page-setups"`) || !strings.Contains(body, modulekit.CoreStylesheet) {
		t.Fatalf("standard setup tab: %q %s", got, body)
	}
	// The frame sends the context token as a header: the screen still gets its bar.
	if r := k.Admin.Do("GET", phonegoogle.Prefix+"/setup", nil, "X-Togavsu-Context-Token", tok); !strings.Contains(r.Body, `class="page-setups"`) {
		t.Fatalf("setup with a header token has no setup bar: %s", r.Body)
	}
	body = open("/health?edit=1")
	if got := drawnPanels(body); got != "voice activity|" || !strings.Contains(body, `aria-label="Hide: Voice capture"`) {
		t.Fatalf("health in Customize: %q %s", got, body)
	}
	back := layoutBackRe.FindStringSubmatch(body)
	if back == nil {
		t.Fatalf("no layout form: %s", body)
	}
	frame := k.NewClient() // a frame is an opaque origin: no session cookie
	r := frame.Do("POST", phonegoogle.Prefix+"/layout/panel", url.Values{"context": {tok}, "page": {"health"}, "back": {html.UnescapeString(back[1])},
		"panel": {"activity"}, "op": {modulekit.PanelSide}, "edit": {"1"}})
	if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, phonegoogle.Prefix+"/health?") || !strings.Contains(r.Loc, "Panel+moved") {
		t.Fatalf("panel form: %d %s %s", r.Code, r.Loc, r.Body)
	}
	if got := drawnPanels(open("/health?x=1")); got != "voice|activity" {
		t.Fatalf("health after Customize: %q", got)
	}
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/me/layout?page="+setupPage, map[string]any{"widgets": []map[string]any{
		{"widget_id": "capture", "x": 0, "y": 0, "w": 8, "h": 1}, {"widget_id": "signin", "x": 0, "y": 1, "w": 8, "h": 1},
		{"widget_id": "scopes", "x": 0, "y": 2, "w": 8, "h": 1, "hidden": true}, {"widget_id": "calling", "x": 0, "y": 3, "w": 8, "h": 1}}})
	if got := drawnPanels(open("/setup?x=1")); got != "capture signin calling|" {
		t.Fatalf("setup after the agent's write: %q", got)
	}
}

// The module's layout agent endpoints change the admin's arrangement through the core
// and refuse a page the module does not declare.
func TestGoogleLayoutAgentEndpoints(t *testing.T) {
	k := newKit(t)
	tok := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	agent := k.NewClient()
	call := func(method, path string, body any, want int) coretest.Resp {
		t.Helper()
		r := agent.Do(method, phonegoogle.Prefix+path, body, "X-Togavsu-Context-Token", tok)
		if r.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		return r
	}
	if r := call("GET", "/api/layouts/health", nil, http.StatusOK); !strings.Contains(r.Body, `"id":"activity"`) {
		t.Fatalf("arrangement read: %s", r.Body)
	}
	call("POST", "/api/layouts/health/panels/voice/hide", map[string]any{}, http.StatusOK)
	r := k.Admin.Do("GET", phonegoogle.Prefix+"/health?context="+url.QueryEscape(tok), nil)
	if got := drawnPanels(r.Body); got != "activity|" {
		t.Fatalf("health after the agent's hide: %q", got)
	}
	call("POST", "/api/layouts/health/setups", map[string]any{"name": "Activity only"}, http.StatusOK)
	call("POST", "/api/layouts/health/reset", map[string]any{"setup_id": string(modulekit.LayoutStandard)}, http.StatusOK)
	r = k.Admin.Do("GET", phonegoogle.Prefix+"/health?context="+url.QueryEscape(tok), nil)
	if got := drawnPanels(r.Body); got != "voice activity|" {
		t.Fatalf("health after reset: %q", got)
	}
	call("GET", "/api/layouts/calls", nil, http.StatusNotFound)
}
