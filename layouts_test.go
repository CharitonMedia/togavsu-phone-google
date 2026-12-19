package phonegoogle

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every declared panel has a body template, and with no core to answer each screen
// draws in the declared order with no setup bar.
func TestScreensFallBackToDeclaredOrder(t *testing.T) {
	pages, err := declaredPages()
	if err != nil {
		t.Fatal(err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	s := New(Config{Core: dead.URL, Token: "synthetic-token", Log: log.New(io.Discard, "", 0)})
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
		r := httptest.NewRequest("GET", "/"+page+"?context=synthetic-context&edit=1", nil)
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
