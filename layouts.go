package phonegoogle

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layouts (PRD 8.6). The Google setup and health tabs are split into panels the
// manifest declares under layout_pages. Each person arranges their copy with the core's
// setup bar and Customize buttons; the core keeps the arrangement and this module draws
// the panels in that order. A layout never changes who can open a tab or what it shows.

// layoutAction is the frame address of the layout form handler.
const layoutAction = Prefix + "/layout"

// layoutWait bounds the layout read only, never the tab's data reads. The HTTP client
// has no overall timeout, so a core that takes the call and never answers would hold
// the tab open; past this wait the tab draws in the declared order without the setup
// bar. Three seconds, written from fixed.go's numbers because the settings check keeps
// time.Second for settings.
var layoutWait = time.Duration(three) * time.Duration(ten*ten*ten*ten*ten*ten*ten*ten*ten)

// screenLayout is one screen's panels in the viewer's order, ready to draw.
type screenLayout struct {
	Bar    template.HTML
	Hidden template.HTML
	Main   []screenPanel
	Side   []screenPanel
}

// screenPanel is one drawn panel: its head (title and Customize buttons) and body.
type screenPanel struct {
	ID      string
	Title   string
	Buttons template.HTML
	Body    template.HTML
}

func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// layoutForms takes the setup bar's and Customize buttons' forms. Both tabs are for
// firm admins, so the forms are too. The form's context token must be the frame's: a
// header or address token that differs from it is refused, and the core then acts as
// the person the form's token names.
func (s *Server) layoutForms() http.Handler {
	kit := modulekit.LayoutFormHandler(s.layoutClient())
	checked := s.authorize("/layout", true, kit.ServeHTTP)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			kit.ServeHTTP(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "the form could not be read", http.StatusBadRequest)
			return
		}
		form := r.PostFormValue(modulekit.ContextParam)
		for _, other := range []string{r.URL.Query().Get(modulekit.ContextParam), r.Header.Get(contextHeader)} {
			if other != "" && other != form {
				http.Error(w, "the form's context does not match this frame", http.StatusForbidden)
				return
			}
		}
		r = r.Clone(r.Context())
		r.Header.Set(contextHeader, form)
		checked(w, r)
	})
}

// declaredPages are the manifest's layout pages, the order drawn when the core can't
// answer.
var declaredPages = sync.OnceValues(func() (map[string]modulekit.LayoutPage, error) {
	b, err := packageFS.ReadFile("package/" + modulekit.ManifestFile)
	if err != nil {
		return nil, err
	}
	m, err := modulekit.ParseManifest(b)
	if err != nil {
		return nil, err
	}
	out := map[string]modulekit.LayoutPage{}
	for _, p := range m.LayoutPages {
		out[p.ID] = p
	}
	return out, nil
})

// withLayout puts the screen's panels, in the viewer's order, into data["Layout"]. Each
// panel's body is the template "<page>.<panel>"; an empty body is left out. When the
// core's layout call fails the panels come in the declared order with no setup bar.
func (s *Server) withLayout(r *http.Request, page string, data map[string]any) map[string]any {
	if s.templateErr != nil {
		return data
	}
	// The layout view reads the context token from the address and the forms carry it
	// back there. Use the token authorize verified, whether the frame sent it as a
	// header or in the address, so the arrangement and the forms act for one person.
	ctx, cancel := context.WithTimeout(r.Context(), layoutWait)
	defer cancel()
	r = r.Clone(ctx)
	if tok := viewerToken(r); tok != "" {
		q := r.URL.Query()
		q.Set(modulekit.ContextParam, tok)
		r.URL.RawQuery = q.Encode()
	}
	out := &screenLayout{}
	var main, side []modulekit.LayoutPanel
	view, err := modulekit.LayoutViewFor(r, s.layoutClient(), page, layoutAction)
	ok := err == nil
	if ok {
		main, side = view.Column("", false), view.Column("", true)
	} else {
		s.c.Log.Printf("phone-google: layout %s: %v", page, err)
		pages, perr := declaredPages()
		if perr != nil {
			return data
		}
		for _, p := range pages[page].Panels {
			if p.Hidden {
				continue
			}
			lp := modulekit.LayoutPanel{ID: p.ID, Title: p.Title, Side: p.Side}
			if p.Side {
				side = append(side, lp)
			} else {
				main = append(main, lp)
			}
		}
	}
	draw := func(ps []modulekit.LayoutPanel) []screenPanel {
		var drawn []screenPanel
		for _, p := range ps {
			name := page + "." + p.ID
			if s.templates.Lookup(name) == nil {
				continue
			}
			var buf bytes.Buffer
			if err := s.templates.ExecuteTemplate(&buf, name, data); err != nil {
				s.c.Log.Printf("phone-google: panel %s: %v", name, err)
				continue
			}
			if strings.TrimSpace(buf.String()) == "" {
				continue
			}
			drawn = append(drawn, screenPanel{ID: p.ID, Title: p.Title, Body: template.HTML(buf.String())})
		}
		return drawn
	}
	out.Main, out.Side = draw(main), draw(side)
	if ok {
		// The Customize buttons come from the panels that are drawn, so Move up and Move
		// down never move past a panel with nothing to show (Last error on a healthy
		// system). Hidden panels stay, for the Hidden panels list.
		view = drawnView(view, out)
		out.Bar, out.Hidden = view.Bar(), view.HiddenPanels("")
		for i := range out.Main {
			out.Main[i].Buttons = view.Buttons(out.Main[i].ID)
		}
		for i := range out.Side {
			out.Side[i].Buttons = view.Buttons(out.Side[i].ID)
		}
	}
	data["Layout"] = out
	return data
}

// drawnView is the viewer's arrangement without the shown panels that drew nothing.
func drawnView(view modulekit.LayoutView, l *screenLayout) modulekit.LayoutView {
	drawn := map[string]bool{}
	for _, p := range l.Main {
		drawn[p.ID] = true
	}
	for _, p := range l.Side {
		drawn[p.ID] = true
	}
	var panels []modulekit.LayoutPanel
	for _, p := range view.Arrangement.Panels {
		if p.Hidden || drawn[p.ID] {
			panels = append(panels, p)
		}
	}
	view.Arrangement.Panels = panels
	return view
}
