package phonegoogle

import (
	"context"
	"net/http"
	"strings"
)

// viewerTokenKey holds the context token authorize verified, so the screen's layout
// read and forms act for that person.
type viewerTokenKey struct{}

// viewerToken is the context token authorize verified for this request.
func viewerToken(r *http.Request) string {
	tok, _ := r.Context().Value(viewerTokenKey{}).(string)
	return tok
}

// authorize checks the viewer's context token with the core. Admin routes, and every
// write, also need the admin role.
func (s *Server) authorize(path string, adminRoute bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Togavsu-Context-Token")
		if tok == "" && (strings.HasPrefix(path, "/setup") || path == "/health") {
			tok = r.URL.Query().Get("context")
		}
		if tok == "" {
			refuse(w, path, http.StatusUnauthorized, "unauthenticated", "context token required")
			return
		}
		var v struct {
			UserID string   `json:"viewer_user_id"`
			Roles  []string `json:"roles"`
		}
		status, err := s.api(r.Context(), http.MethodPost, "/api/v1/modules/"+ID+"/context-tokens/verify", tok, nil, &v)
		if err != nil && (status == zero || status >= http.StatusInternalServerError) {
			// The core could not answer: not a refusal of the token.
			refuse(w, path, http.StatusServiceUnavailable, "unavailable", "The core is not reachable. Try again.")
			return
		}
		if err != nil || v.UserID == "" {
			refuse(w, path, http.StatusUnauthorized, "unauthenticated", "context token invalid")
			return
		}
		admin := adminRoute || r.Method == http.MethodPost
		if admin {
			ok := false
			for _, role := range v.Roles {
				if role == "admin" {
					ok = true
				}
			}
			if !ok {
				refuse(w, path, http.StatusForbidden, "not_allowed", "admin required")
				return
			}
		}
		// The core validates session-bound frame CSRF before proxying writes.
		// It strips cookies in both directions; the verified viewer context above
		// authenticates the module request, including cookie-free opaque frames.
		next(w, r.WithContext(context.WithValue(r.Context(), viewerTokenKey{}, tok)))
	}
}

// refuse answers agent calls with the JSON error shape openapi.json lists, and pages
// with plain text.
func refuse(w http.ResponseWriter, path string, status int, code, message string) {
	if strings.HasPrefix(path, "/api/") {
		writeJSON(w, status, map[string]string{"code": code, "message": message})
		return
	}
	http.Error(w, message, status)
}
