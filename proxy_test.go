package phonegoogle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// ProxyFromEnvironment caches its environment, so exercise the production defaults
// in a fresh process. The local proxy refuses CONNECT and never contacts a provider.
func TestOutboundHTTPSProxy(t *testing.T) {
	if os.Getenv("MODULE_PROXY_TEST_CHILD") == "1" {
		exerciseOutboundProxy(t)
		return
	}
	var mu sync.Mutex
	connects := map[string]int{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("proxy method %s, want CONNECT", r.Method)
		}
		mu.Lock()
		connects[r.Host]++
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOutboundHTTPSProxy$")
	cmd.Env = []string{"MODULE_PROXY_TEST_CHILD=1", "HTTPS_PROXY=" + proxy.URL, "NO_PROXY=core"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proxy subprocess: %v\n%s", err, out)
	}
	mu.Lock()
	defer mu.Unlock()
	want := map[string]int{"oauth2.googleapis.com:443": 1, "www.googleapis.com:443": 2, "meet.googleapis.com:443": 1, "admin.googleapis.com:443": 1, "workspaceevents.googleapis.com:443": 1, "pubsub.googleapis.com:443": 1}
	if len(connects) != len(want) {
		t.Errorf("proxy destinations = %v, want %v", connects, want)
	}
	for host, count := range want {
		if connects[host] != count {
			t.Errorf("proxy CONNECT count for %s: %d, want %d", host, connects[host], count)
		}
	}
}

func exerciseOutboundProxy(t *testing.T) {
	ctx := context.Background()
	settings := map[string]string{"auth_mode": "oauth", "oauth_client_id": t.Name(), "oauth_client_secret": t.Name(), "oauth_refresh_token": t.Name(), "impersonate_user": "", "service_account_json": ""}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/modules/phone-google/settings" {
			t.Errorf("unexpected core path %s", r.URL.Path)
		}
		var rows []map[string]string
		for key, value := range settings {
			rows = append(rows, map[string]string{"key": key, "value": value})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer core.Close()
	s := New(Config{Core: core.URL, Now: func() time.Time { return time.Time{} }})
	if _, err := s.accessToken(ctx, false); err == nil {
		t.Fatal("OAuth passed the refusing proxy")
	}
	// Freeze the clock before a cached token's expiry to exercise every API host.
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	s.authHash, s.access, s.expires = sha256.Sum256(raw), t.Name(), time.Now()
	g := &googleClient{s: s}
	for _, path := range []string{"/calendar/v3/calendars/primary/events", "/v2/conferenceRecords", "/admin/directory/v1/users", "/v1/subscriptions", "/v1/projects/synthetic/subscriptions/synthetic:pull"} {
		if _, err := g.request(ctx, http.MethodGet, path, nil); err == nil {
			t.Fatalf("%s API passed the refusing proxy", path)
		}
	}
	if _, err := s.googleCerts(ctx); err == nil {
		t.Fatal("certificate fetch passed the refusing proxy")
	}
}
