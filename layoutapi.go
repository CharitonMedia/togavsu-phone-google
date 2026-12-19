package phonegoogle

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Agent endpoints for screen layouts. Each Customize and setup action on the Google
// setup and health tabs is also a JSON call under /m/phone-google/api/layouts/{page}.
// The module passes the call to the core's module layout API as the viewer the context
// token names, and answers the core's JSON as is: the arrangement after the change, or
// {"acknowledged": true} when the core sends no panels. Both tabs are for firm admins,
// so these calls are too.

// layoutAPIPrefix is the path of the layout agent endpoints.
const layoutAPIPrefix = "/api/layouts/"

var (
	layoutPathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

	layoutSchema = object(nil, map[string]any{
		"page":         str("Core page id, m.phone-google.<page>"),
		"panels":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Every panel in display order, hidden ones in their place"},
		"setups":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Your saved setups"},
		"current":      str("Name of the setup the tab shows now, empty for unsaved changes"),
		"acknowledged": map[string]any{"type": "boolean", "description": "True when the core made the change and sent no arrangement"},
	})
	layoutPanelBody = object(nil, map[string]any{
		"past": str("For up and down: the shown panel to move past"),
	})
	layoutSaveBody = object([]string{"name"}, map[string]any{
		"name":    str("Name of the new saved setup"),
		"default": map[string]any{"type": "boolean", "description": "Open this setup by default"},
	})
	layoutRenameBody = object([]string{"name"}, map[string]any{"name": str("New name of the saved setup")})
	layoutResetBody  = object(nil, map[string]any{
		"setup_id": str("Saved setup to open; empty opens the default setup, else the standard layout"),
	})
	layoutRoleBody = object([]string{"role"}, map[string]any{"role": str("Role whose starting layout this becomes, such as staff")})
)

// layoutRoutes are the layout agent endpoints, in the order the core lists its calls.
func (s *Server) layoutRoutes() []route {
	const base = "/api/layouts/{page}"
	rt := func(method, sub, id, summary string, body map[string]any) route {
		return route{Method: method, Path: base + sub, OperationID: id, Summary: summary, Admin: true, Body: body,
			BodyOptional: sub == "/panels/{panel}/{op}" || sub == "/reset", Idempotent: method != http.MethodGet,
			Result: layoutSchema, handler: s.apiLayout(method, sub)}
	}
	return []route{
		rt(http.MethodGet, "", "getLayout", "Read your arrangement of a Google tab (setup or health)", nil),
		rt(http.MethodPost, "/panels/{panel}/{op}", "moveLayoutPanel", "Hide, show or move a panel on a Google tab (op: hide, show, up, down, side or main)", layoutPanelBody),
		rt(http.MethodPost, "/setups", "saveLayoutSetup", "Save the current arrangement of a Google tab as a named setup", layoutSaveBody),
		rt(http.MethodPost, "/setups/{setup_id}/apply", "applyLayoutSetup", "Open a saved setup", nil),
		rt(http.MethodPost, "/setups/{setup_id}/default", "defaultLayoutSetup", "Make a saved setup the one that opens by default", nil),
		rt(http.MethodPost, "/setups/{setup_id}/rename", "renameLayoutSetup", "Rename a saved setup", layoutRenameBody),
		rt(http.MethodPost, "/setups/{setup_id}/overwrite", "overwriteLayoutSetup", "Replace a saved setup with the current arrangement", nil),
		rt(http.MethodDelete, "/setups/{setup_id}", "deleteLayoutSetup", "Delete a saved setup", nil),
		rt(http.MethodPost, "/reset", "resetLayout", "Reset a Google tab to a saved setup or the standard layout", layoutResetBody),
		rt(http.MethodPost, "/role-layout", "setRoleLayout", "Use the current arrangement as a role's starting layout (the core decides who may)", layoutRoleBody),
	}
}

// layoutReady answers that the core is not reachable when the module has no core
// address or token, before the context check tries the core.
func (s *Server) layoutReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(s.c.Core) == "" || strings.TrimSpace(s.c.Token) == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "unavailable", "message": "The core is not reachable. Try again."})
			return
		}
		next(w, r)
	}
}

// apiLayout passes one layout call for a declared page to the core. sub is the call's
// path after the page, with {name} filled from the request's path.
func (s *Server) apiLayout(method, sub string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page := r.PathValue("page")
		pages, err := declaredPages()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "The layout pages could not be read."})
			return
		}
		if _, ok := pages[page]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "This module has no such page."})
			return
		}
		path := "/api/v1/modules/" + ID + "/layout-pages/" + url.PathEscape(page) +
			layoutPathParam.ReplaceAllStringFunc(sub, func(m string) string {
				return url.PathEscape(r.PathValue(strings.Trim(m, "{}")))
			})
		var body io.Reader
		if method != http.MethodGet && method != http.MethodDelete {
			b, ok := layoutBody(w, r)
			if !ok {
				return
			}
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(r.Context(), method, strings.TrimRight(s.c.Core, "/")+path, body)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "The layout call could not be made."})
			return
		}
		req.Header.Set("Authorization", "Bearer "+s.c.Token)
		req.Header.Set(contextHeader, viewerToken(r))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := s.c.HTTP.Do(req)
		if err != nil {
			s.c.Log.Printf("phone-google: layout %s %s: core unreachable", method, page)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "unavailable", "message": "The core is not reachable. Try again."})
			return
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxContractBodyBytes)))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "The core's answer could not be read."})
			return
		}
		if resp.StatusCode >= http.StatusBadRequest {
			status, problem := layoutError(resp.StatusCode, raw)
			writeJSON(w, status, problem)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
}

// layoutBody is the call's JSON object, or {} when the agent sent no body.
func layoutBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(maxContractBodyBytes)))
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the body is not readable"})
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == zero {
		return []byte("{}"), true
	}
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the body is not a JSON object"})
		return nil, false
	}
	b, err := json.Marshal(in)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the body is not a JSON object"})
		return nil, false
	}
	return b, true
}

// layoutError maps the core's layout error code to this module's error shape and
// status.
func layoutError(status int, raw []byte) (int, map[string]string) {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Message == "" {
		e.Message = "The core refused the layout change."
	}
	switch e.Code {
	case "validation":
		return http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": e.Message}
	case "forbidden":
		return http.StatusForbidden, map[string]string{"code": "not_allowed", "message": e.Message}
	case "not_found":
		return http.StatusNotFound, map[string]string{"code": "not_found", "message": e.Message}
	case "layout_limit", "conflict", "idempotency_conflict":
		// A setup limit, a setup name already used, or an Idempotency-Key used for
		// another request.
		return http.StatusConflict, map[string]string{"code": e.Code, "message": e.Message}
	case "scope_denied":
		return http.StatusForbidden, map[string]string{"code": e.Code, "message": e.Message}
	}
	if e.Code == "" {
		e.Code = "unavailable"
	}
	return status, map[string]string{"code": e.Code, "message": e.Message}
}
