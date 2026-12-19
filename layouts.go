package phonegoogle

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
	"sync"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layouts (PRD 8.6). The Google setup and health tabs are split into panels the
// manifest declares under layout_pages. Each person arranges their copy with the core's
// setup bar and Customize buttons; the core keeps the arrangement and this module draws
// the panels in that order. A layout never changes who can open a tab or what it shows.

// layoutAction is the frame address of the layout form handler.
const layoutAction = Prefix + "/layout"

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
	// The frame may send its context token as a header; the layout view reads it from
	// the address, and the forms carry it back there.
	if r.URL.Query().Get(modulekit.ContextParam) == "" {
		if tok := r.Header.Get("X-Togavsu-Context-Token"); tok != "" {
			r = r.Clone(r.Context())
			q := r.URL.Query()
			q.Set(modulekit.ContextParam, tok)
			r.URL.RawQuery = q.Encode()
		}
	}
	out := &screenLayout{}
	var main, side []modulekit.LayoutPanel
	view, err := modulekit.LayoutViewFor(r, s.layoutClient(), page, layoutAction)
	ok := err == nil
	if ok {
		view.CSRF = r.Header.Get(modulekit.FrameSessionCSRFHeader)
		out.Bar, out.Hidden = view.Bar(), view.HiddenPanels("")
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
			sp := screenPanel{ID: p.ID, Title: p.Title, Body: template.HTML(buf.String())}
			if ok {
				sp.Buttons = view.Buttons(p.ID)
			}
			drawn = append(drawn, sp)
		}
		return drawn
	}
	out.Main, out.Side = draw(main), draw(side)
	data["Layout"] = out
	return data
}
