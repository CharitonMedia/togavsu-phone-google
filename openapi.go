package phonegoogle

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// contextHeader carries the viewer's context token on every agent call.
const contextHeader = modulekit.ContextHeader

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func object(required []string, props map[string]any) map[string]any {
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > zero {
		out["required"] = required
	}
	return out
}

var (
	okSchema = object([]string{"ok"}, map[string]any{"ok": map[string]any{"type": "boolean"}})

	setupSchema = object([]string{"auth_mode", "calendar_id", "scopes", "click_to_call_example", "subscription"}, map[string]any{
		"auth_mode":             str("Google sign-in mode: service_account or oauth"),
		"calendar_id":           str("Google Calendar that gets Meet conference data"),
		"scopes":                map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Google scopes the firm grants"},
		"click_to_call_example": str("Sample Google Voice click-to-call address"),
		"subscription": object([]string{"status", "issues", "next_action"}, map[string]any{
			"status":      str("Meet subscription verification: unverified, verified, incomplete, invalid or unavailable"),
			"issues":      map[string]any{"type": "array", "description": "Field-level setup steps for the last verification", "items": object([]string{"field", "message", "step"}, map[string]any{"field": str("The module setting the problem names"), "message": str("What is wrong, in plain words"), "step": str("The setup step that fixes it")})},
			"next_action": str("What to do next after the last verification"),
			"ref":         str("Diagnostic reference to quote when Google could not be reached; absent otherwise"),
			"checked_at":  map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "When the last verification ran, or null if never"},
			"topic":       str("The Pub/Sub topic setting the last verification covered"),
			"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The target resources the last verification covered"},
		}),
	})

	healthSchema = object([]string{"voice_capture_available", "message", "last_error", "click_to_call", "failed_events", "skipped_voice_imports", "last_voice_sync_at", "last_meet_event_at", "meet_subscription"}, map[string]any{
		"voice_capture_available": map[string]any{"type": "boolean", "description": "True when Google Voice log events can be imported as calls"},
		"message":                 str("Plain words on Voice capture"),
		"last_error":              str("Last capture error, or empty"),
		"click_to_call":           map[string]any{"type": "boolean"},
		"failed_events":           map[string]any{"type": "integer", "description": "Event deliveries that failed"},
		"skipped_voice_imports":   map[string]any{"type": "integer", "description": "Voice log events that were not calls"},
		"last_voice_sync_at":      map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "Last Voice sync, or null if never"},
		"last_meet_event_at":      map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "Last Meet event, or null if never"},
		"meet_subscription":       str("Plain words on the Meet subscription verification, kept apart from Voice capture"),
	})

	clickToCallSchema = object([]string{"url", "to_e164"}, map[string]any{
		"url":     str("Google Voice address that opens a call to the number"),
		"to_e164": str("The number, in E.164 form"),
	})

	voiceSyncSchema = object([]string{"ok", "imported", "voice_capture_available", "message"}, map[string]any{
		"ok":                      map[string]any{"type": "boolean"},
		"imported":                map[string]any{"type": "integer", "description": "Calls imported by this sync"},
		"voice_capture_available": map[string]any{"type": "boolean"},
		"message":                 str("Plain words on the sync"),
	})

	ingestSchema = object([]string{"conference_id"}, map[string]any{
		"conference_id": str("Meet conference record id, such as conferenceRecords/abc"),
	})
)

// apiDoc builds openapi.json from routes(): every JSON call under /api/, never a page.
func (s *Server) apiDoc() map[string]any {
	paths := map[string]any{}
	for _, rt := range s.routes() {
		if !hasPrefix(rt.Path, "/api/") || rt.Path == "/api/openapi.json" {
			continue
		}
		item, _ := paths[rt.Path].(map[string]any)
		if item == nil {
			item = map[string]any{}
		}
		result := rt.Result
		if result == nil {
			result = map[string]any{"type": "object"}
		}
		op := map[string]any{
			"operationId": rt.OperationID,
			"summary":     rt.Summary,
			"responses": map[string]any{
				strconv.Itoa(http.StatusOK): map[string]any{
					"description": "OK",
					"content":     map[string]any{"application/json": map[string]any{"schema": result}},
				},
				"default": map[string]any{"$ref": "#/components/responses/Error"},
			},
		}
		if rt.Admin {
			op["description"] = "Firm admins only. Anyone else gets 403."
		}
		var params []any
		for _, m := range layoutPathParam.FindAllStringSubmatch(rt.Path, -one) {
			params = append(params, map[string]any{
				"name": m[one], "in": "path", "required": true, "schema": map[string]any{"type": "string"},
			})
		}
		if len(rt.Query) > zero {
			for _, q := range rt.Query {
				params = append(params, map[string]any{
					"name": q.Name, "in": "query", "required": q.Required,
					"description": q.Description, "schema": map[string]any{"type": "string"},
				})
			}
		}
		if rt.Idempotent {
			params = append(params, map[string]any{
				"name": "Idempotency-Key", "in": "header", "required": false, "schema": map[string]any{"type": "string"},
				"description": "Optional; the core makes the change once for each key",
			})
		}
		if len(params) > zero {
			op["parameters"] = params
		}
		if rt.Body != nil {
			op["requestBody"] = map[string]any{
				"required": !rt.BodyOptional,
				"content":  map[string]any{"application/json": map[string]any{"schema": rt.Body}},
			}
		}
		item[httpMethod(rt.Method)] = op
		paths[rt.Path] = item
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "Google Voice and Meet agent API",
			"version":     Version,
			"description": "Agent API of the phone-google Togavsu module, served by the core under /m/phone-google/api/. Every call carries the viewer's X-Togavsu-Context-Token, and the module acts only as that viewer can.",
		},
		"servers":  []any{map[string]any{"url": Prefix}},
		"security": []any{map[string]any{"contextToken": []any{}}},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"contextToken": map[string]any{"type": "apiKey", "in": "header", "name": contextHeader},
			},
			"responses": map[string]any{
				"Error": map[string]any{
					"description": "Refused or failed",
					"content":     map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}},
				},
			},
			"schemas": map[string]any{
				"Error": object([]string{"code", "message"}, map[string]any{
					"code":    map[string]any{"type": "string"},
					"message": map[string]any{"type": "string"},
				}),
			},
		},
	}
}

func (s *Server) openapi(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.apiDoc())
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
	case http.MethodDelete:
		return "delete"
	default:
		return "post"
	}
}
