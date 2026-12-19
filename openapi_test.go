package phonegoogle

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestOpenAPICoversEveryAPIRoute fails when a registered /api/ call is missing from
// openapi.json, lacks an operationId or summary, or when the document lists a page or
// a call that no longer exists. The core turns each operation into an MCP tool, so this
// list is what an agent can do.
func TestOpenAPICoversEveryAPIRoute(t *testing.T) {
	srv := httptest.NewServer(New(Config{Core: "http://core.invalid"}).Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("openapi.json without a context token: %d", resp.StatusCode)
	}
	var doc struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			SecuritySchemes map[string]map[string]any `json:"securitySchemes"`
		} `json:"components"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != Prefix {
		t.Errorf("servers = %+v, want one with url %s", doc.Servers, Prefix)
	}
	if doc.Components.SecuritySchemes["contextToken"]["name"] != "X-Togavsu-Context-Token" {
		t.Errorf("contextToken scheme = %v", doc.Components.SecuritySchemes["contextToken"])
	}

	want := map[string]bool{}
	for _, rt := range New(Config{}).routes() {
		key := httpMethod(rt.Method) + " " + rt.Path
		if !strings.HasPrefix(rt.Path, "/api/") || rt.Path == "/api/openapi.json" {
			if _, listed := doc.Paths[rt.Path][httpMethod(rt.Method)]; listed {
				t.Errorf("%s is listed in openapi.json but is not a JSON call", key)
			}
			continue
		}
		want[key] = true
		op, ok := doc.Paths[rt.Path][httpMethod(rt.Method)]
		if !ok {
			t.Errorf("%s is registered but missing from openapi.json", key)
			continue
		}
		if id, _ := op["operationId"].(string); id == "" {
			t.Errorf("%s has no operationId", key)
		}
		if sum, _ := op["summary"].(string); sum == "" {
			t.Errorf("%s has no summary", key)
		}
		if rt.Body != nil && op["requestBody"] == nil {
			t.Errorf("%s takes a body but openapi.json has no requestBody", key)
		}
		params, _ := op["parameters"].([]any)
		pathParams := len(regexp.MustCompile(`\{[a-z_]+\}`).FindAllString(rt.Path, -1))
		headers := zero
		if rt.Idempotent {
			headers = one
		}
		if len(params) != len(rt.Query)+pathParams+headers {
			t.Errorf("%s lists %d parameters, route takes %d", key, len(params), len(rt.Query)+pathParams+headers)
		}
	}
	ids := map[string]string{}
	for p, item := range doc.Paths {
		for method, op := range item {
			key := method + " " + p
			if !want[key] {
				t.Errorf("openapi.json lists %s, which is not a registered JSON call", key)
			}
			id, _ := op["operationId"].(string)
			if other, dup := ids[id]; dup {
				t.Errorf("operationId %q is used by %s and %s", id, other, key)
			}
			ids[id] = key
		}
	}
}

// TestAPIRoutesComeFromRoutes fails when a /api/ handler is registered outside
// routes(), where openapi.json would not see it.
func TestAPIRoutesComeFromRoutes(t *testing.T) {
	direct := regexp.MustCompile(`HandleFunc\("[A-Z]+ /api/`)
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if loc := direct.FindIndex(src); loc != nil {
			t.Errorf("%s registers a /api/ route outside routes(): %s", name, src[loc[0]:loc[1]])
		}
	}
}

// TestScreenActionsHaveAPICalls fails when a page form posts somewhere other than a
// route that has a matching /api/ call, so every button stays reachable by agents.
func TestScreenActionsHaveAPICalls(t *testing.T) {
	routes := New(Config{}).routes()
	api := map[string]bool{}
	for _, rt := range routes {
		if strings.HasPrefix(rt.Path, "/api/") {
			api[rt.Method+" "+rt.Path] = true
		}
	}
	// Each screen route and the JSON call that does the same thing.
	twins := map[string]string{
		"GET /setup":               "GET /api/setup",
		"POST /setup/subscription": "POST /api/subscription",
		"GET /health":              "GET /api/health",
	}
	for _, rt := range routes {
		if strings.HasPrefix(rt.Path, "/api/") || strings.HasPrefix(rt.Path, "/contracts/") {
			continue
		}
		key := rt.Method + " " + rt.Path
		twin, ok := twins[key]
		if !ok {
			t.Errorf("screen route %s has no JSON call listed here", key)
			continue
		}
		if !api[twin] {
			t.Errorf("screen route %s: JSON call %s is not registered", key, twin)
		}
	}
	actions := regexp.MustCompile(`action="\{\{\.(\w+)\}\}"`)
	names, err := filepath.Glob("pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range actions.FindAllSubmatch(src, -1) {
			if string(m[1]) != "SubscriptionAction" {
				t.Errorf("%s posts to %s, which has no JSON call listed here", name, m[1])
			}
		}
	}
}

// The layout calls list the Idempotency-Key the module passes to the core, and the
// bodies an agent may leave out are not required.
func TestOpenAPILayoutCalls(t *testing.T) {
	paths := New(Config{}).apiDoc()["paths"].(map[string]any)
	op := func(path, method string) map[string]any {
		return paths[path].(map[string]any)[method].(map[string]any)
	}
	hasKey := func(o map[string]any) bool {
		params, _ := o["parameters"].([]any)
		for _, p := range params {
			if m := p.(map[string]any); m["in"] == "header" && m["name"] == "Idempotency-Key" && m["required"] == false {
				return true
			}
		}
		return false
	}
	for _, c := range []struct{ path, method string }{
		{"/api/layouts/{page}/panels/{panel}/{op}", "post"}, {"/api/layouts/{page}/setups", "post"},
		{"/api/layouts/{page}/setups/{setup_id}", "delete"}, {"/api/layouts/{page}/reset", "post"},
	} {
		if !hasKey(op(c.path, c.method)) {
			t.Errorf("%s %s does not list Idempotency-Key", c.method, c.path)
		}
	}
	if hasKey(op("/api/layouts/{page}", "get")) {
		t.Error("the layout read lists Idempotency-Key")
	}
	for path, want := range map[string]bool{"/api/layouts/{page}/panels/{panel}/{op}": false, "/api/layouts/{page}/reset": false, "/api/layouts/{page}/setups": true} {
		if got := op(path, "post")["requestBody"].(map[string]any)["required"]; got != want {
			t.Errorf("%s body required %v, want %v", path, got, want)
		}
	}
}
