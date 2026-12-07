package phonegoogle

import (
	"net/http"
	"strings"
)

func (s *Server) authorize(path string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Togavsu-Context-Token")
		if tok == "" && (strings.HasPrefix(path, "/setup") || path == "/health") {
			tok = r.URL.Query().Get("context")
		}
		if tok == "" {
			http.Error(w, "context token required", http.StatusUnauthorized)
			return
		}
		var v struct {
			UserID string   `json:"viewer_user_id"`
			Roles  []string `json:"roles"`
		}
		if _, err := s.api(r.Context(), http.MethodPost, "/api/v1/modules/"+ID+"/context-tokens/verify", tok, nil, &v); err != nil || v.UserID == "" {
			http.Error(w, "context token invalid", http.StatusUnauthorized)
			return
		}
		admin := strings.HasPrefix(path, "/setup") || path == "/health" || path == "/api/health" || r.Method == http.MethodPost
		if admin {
			ok := false
			for _, role := range v.Roles {
				if role == "admin" {
					ok = true
				}
			}
			if !ok {
				http.Error(w, "admin required", http.StatusForbidden)
				return
			}
		}
		// The core validates session-bound frame CSRF before proxying writes.
		// It strips cookies in both directions; the verified viewer context above
		// authenticates the module request, including cookie-free opaque frames.
		next(w, r)
	}
}
