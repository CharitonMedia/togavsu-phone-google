package phonegoogle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// fakeToken is a fake token made at runtime, so no token is committed in a test.
func fakeToken(t *testing.T, kind string) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return kind + "-" + hex.EncodeToString(b)
}

// Every declared panel has a body template, and with no core to answer each screen
// draws in the declared order with no setup bar.
func TestScreensFallBackToDeclaredOrder(t *testing.T) {
	pages, err := declaredPages()
	if err != nil {
		t.Fatal(err)
	}
	modTok, ctxTok := fakeToken(t, "module"), fakeToken(t, "context")
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	s := New(Config{Core: dead.URL, Token: modTok, Log: log.New(io.Discard, "", 0)})
	want := map[string]string{"setup": "signin scopes calling capture", "health": "voice activity error"}
	if len(pages) != len(want) {
		t.Fatalf("declared pages: %d", len(pages))
	}
	for page, order := range want {
		for _, p := range pages[page].Panels {
			if s.templates.Lookup(page+"."+p.ID) == nil {
				t.Errorf("panel %s.%s has no template", page, p.ID)
			}
		}
		r := httptest.NewRequest("GET", "/"+page+"?context="+ctxTok+"&edit=1", nil)
		data := s.withLayout(r, page, map[string]any{"Scopes": []string{"calendar.events"}, "LastError": "synthetic error"})
		l, _ := data["Layout"].(*screenLayout)
		if l == nil {
			t.Fatalf("%s: no layout", page)
		}
		var ids []string
		for _, p := range l.Main {
			ids = append(ids, p.ID)
			if p.Buttons != "" {
				t.Errorf("%s fallback drew Customize buttons", page)
			}
		}
		if got := strings.Join(ids, " "); got != order || len(l.Side) != 0 || l.Bar != "" {
			t.Errorf("%s fallback %q, want %q", page, got, order)
		}
	}
}

// arrangedServer is a module whose core answers every layout read with panels.
func arrangedServer(t *testing.T, panels []modulekit.LayoutPanel) *Server {
	t.Helper()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(modulekit.LayoutArrangement{Page: "m.phone-google.health", Panels: panels})
	}))
	t.Cleanup(core.Close)
	return New(Config{Core: core.URL, Token: fakeToken(t, "module"), Log: log.New(io.Discard, "", 0)})
}

// verified is a tab request as authorize passes it on: with the token it verified.
func verified(r *http.Request, tok string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), viewerTokenKey{}, tok))
}

// On a healthy system Last error draws nothing, so Customize moves the other panels
// past each other, never past it.
func TestCustomizeButtonsSkipEmptyPanels(t *testing.T) {
	ctxTok := fakeToken(t, "context")
	s := arrangedServer(t, []modulekit.LayoutPanel{
		{ID: "voice", Title: "Voice capture", Column: "main"},
		{ID: "error", Title: "Last error", Column: "main", Order: 1},
		{ID: "activity", Title: "Activity", Column: "main", Order: 2},
	})
	r := verified(httptest.NewRequest("GET", "/health?edit=1", nil), ctxTok)
	l := s.withLayout(r, "health", map[string]any{"LastError": ""})["Layout"].(*screenLayout)
	if len(l.Main) != 2 || l.Main[0].ID != "voice" || l.Main[1].ID != "activity" {
		t.Fatalf("drawn %+v", len(l.Main))
	}
	voice, activity := string(l.Main[0].Buttons), string(l.Main[1].Buttons)
	if !strings.Contains(voice, `name="past" value="activity"`) || strings.Contains(voice, `value="error"`) {
		t.Fatal("Move down on Voice capture does not move past the next drawn panel")
	}
	if !strings.Contains(activity, `name="past" value="voice"`) || strings.Contains(activity, `value="error"`) {
		t.Fatal("Move up on Activity does not move past the drawn panel above it")
	}
}

// With every main panel hidden, the side panels still sit in the side column.
func TestSidePanelsStayInTheSideColumn(t *testing.T) {
	ctxTok := fakeToken(t, "context")
	s := arrangedServer(t, []modulekit.LayoutPanel{
		{ID: "voice", Title: "Voice capture", Column: "main", Hidden: true},
		{ID: "activity", Title: "Activity", Column: "side", Side: true, Order: 1},
	})
	r := verified(httptest.NewRequest("GET", "/health", nil), ctxTok)
	data := s.withLayout(r, "health", map[string]any{})
	var buf strings.Builder
	if err := s.templates.ExecuteTemplate(&buf, "screen", data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<div class="matter-main"></div><div class="matter-side"><section class="card panel" id="panel-activity"`) {
		t.Fatal("the side panel left the side column when the main column was empty")
	}
}

// A core that takes the layout call and never answers gives the declared order, with
// no setup bar, within the layout wait.
func TestLayoutReadIsBounded(t *testing.T) {
	stop := make(chan struct{})
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer core.Close()
	defer close(stop)
	s := New(Config{Core: core.URL, Token: fakeToken(t, "module"), Log: log.New(io.Discard, "", 0)})
	start := time.Now()
	r := verified(httptest.NewRequest("GET", "/health", nil), fakeToken(t, "context"))
	l := s.withLayout(r, "health", map[string]any{"LastError": "synthetic error"})["Layout"].(*screenLayout)
	if took := time.Since(start); took > layoutWait+time.Second {
		t.Fatalf("the layout read waited %v", took)
	}
	var ids []string
	for _, p := range l.Main {
		ids = append(ids, p.ID)
	}
	if got := strings.Join(ids, " "); got != "voice activity error" || l.Bar != "" {
		t.Fatalf("stalled core: order %q, bar drawn %v", got, l.Bar != "")
	}
}
