package phonegoogle

import (
	"net/http"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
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
		isForm := strings.HasPrefix(path, "/setup/") || strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
		if r.Method == http.MethodPost && isForm {
			cookie, err := r.Cookie(modulekit.PublicCSRFCookie)
			if err != nil || modulekit.CheckPublicCSRF(cookie.Value, r.FormValue("csrf")) != nil {
				http.Error(w, "CSRF check failed", http.StatusForbidden)
				return
			}
		}
		next(w, r)
	}
}
