package phonegoogle

import (
	"encoding/json"
	"net/http"
)

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	paths := map[string]any{}
	for _, rt := range s.routes() {
		if !hasPrefix(rt.Path, "/api/") {
			continue
		}
		paths[rt.Path] = map[string]any{
			httpMethod(rt.Method): map[string]any{
				"summary": rt.Summary,
				"responses": map[string]any{
					"200": map[string]any{"description": "OK"},
				},
			},
		}
	}
	doc := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":   "Google Voice and Meet agent API",
			"version": Version,
		},
		"paths": paths,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func hasPrefix(s, p string) bool {
	return len(s) >= len(p) && s[:len(p)] == p
}

func httpMethod(m string) string {
	switch m {
	case http.MethodGet:
		return "get"
	case http.MethodPost:
		return "post"
	case http.MethodPatch:
		return "patch"
	default:
		return "post"
	}
}
