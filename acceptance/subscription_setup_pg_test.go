package acceptance

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// F05: missing and malformed Meet subscription settings become actionable validation
// on both the JSON call and the setup form — never a provider 502, never a provider
// body. The malformed cases are real settings problems, so the worker records them too.
func TestSubscriptionInvalidSettingsAreValidationNotUnavailable(t *testing.T) {
	k := newKit(t)
	for _, c := range []struct {
		name        string
		topic       string
		targets     string
		wantMessage string
	}{
		{"malformed topic", "synthetic", `["//meet.googleapis.com/spaces/synthetic"]`, "projects/PROJECT/topics/TOPIC"},
		{"targets are not a JSON list", "projects/synthetic/topics/meet", "invalid", "not a JSON list"},
		{"blank target entry", "projects/synthetic/topics/meet", `[""]`, "Target 1 is empty"},
		{"foreign target entry", "projects/synthetic/topics/meet", `["https://example.com/x"]`, "must be a Meet space"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k.setSetting("workspace_events_topic", c.topic)
			k.setSetting("workspace_events_targets", c.targets)
			r := k.moduleDo("POST", "/api/subscription", nil)
			if r.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status: %d %s", r.Code, r.Body)
			}
			var out struct{ Code, Message string }
			if err := json.Unmarshal([]byte(r.Body), &out); err != nil || out.Code != "validation_failed" || !strings.Contains(out.Message, c.wantMessage) {
				t.Fatalf("validation: %d %s", r.Code, r.Body)
			}
			if strings.Contains(out.Message, "Meet subscription settings are incomplete") {
				t.Fatalf("malformed settings reported as incomplete: %s", r.Body)
			}
			if k.fake.SubscriptionCount() != 0 {
				t.Fatal("invalid settings created a subscription")
			}
			// The setup tab names the fix, and GET /api/setup returns the same state.
			page := k.moduleDo("GET", "/setup", nil)
			if page.Code != http.StatusOK || !strings.Contains(page.Body, "Needs a fix") {
				t.Fatalf("setup tab: %d %s", page.Code, page.Body)
			}
			api := k.moduleDo("GET", "/api/setup", nil)
			var setup struct {
				Subscription struct {
					Status string `json:"status"`
					Issues []struct {
						Field   string `json:"field"`
						Message string `json:"message"`
						Step    string `json:"step"`
					} `json:"issues"`
				} `json:"subscription"`
			}
			if err := json.Unmarshal([]byte(api.Body), &setup); err != nil || setup.Subscription.Status != "invalid" || len(setup.Subscription.Issues) == 0 {
				t.Fatalf("api setup: %s", api.Body)
			}
			for _, issue := range setup.Subscription.Issues {
				if issue.Field == "" || issue.Message == "" || issue.Step == "" {
					t.Fatalf("issue lacks a field, message or step: %+v", issue)
				}
			}
			// A malformed list is a real settings problem for the worker, not a quiet pass.
			if err := k.server.Reconcile(context.Background()); err == nil || err.Error() != "Reconcile failed: subscriptions" {
				t.Fatalf("worker: %v", err)
			}
		})
	}
}

// An unexpected Google failure answers unavailable with an opaque reference to quote,
// and the provider's body never reaches a screen, a log line a firm reads, or the JSON.
func TestSubscriptionUpstreamFailureHasOpaqueRefAndNoProviderBody(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	k.fake.SetSubscriptionFailure(true)
	r := k.moduleDo("POST", "/api/subscription", nil)
	if r.Code != http.StatusBadGateway {
		t.Fatalf("status: %d %s", r.Code, r.Body)
	}
	if r.JSON["code"] != "unavailable" {
		t.Fatalf("code: %s", r.Body)
	}
	if strings.Contains(r.Body, "synthetic provider detail") {
		t.Fatalf("provider body leaked: %s", r.Body)
	}
	// The persisted state carries an opaque pg-sub- reference, and the tab shows it.
	api := k.moduleDo("GET", "/api/setup", nil)
	var setup struct {
		Subscription struct {
			Status     string `json:"status"`
			Ref        string `json:"ref"`
			NextAction string `json:"next_action"`
		} `json:"subscription"`
	}
	if err := json.Unmarshal([]byte(api.Body), &setup); err != nil || setup.Subscription.Status != "unavailable" ||
		!strings.HasPrefix(setup.Subscription.Ref, "pg-sub-") || setup.Subscription.NextAction == "" {
		t.Fatalf("api setup: %s", api.Body)
	}
	page := k.moduleDo("GET", "/setup", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Google could not be reached") ||
		!strings.Contains(page.Body, setup.Subscription.Ref) || strings.Contains(page.Body, "synthetic provider detail") {
		t.Fatalf("setup tab: %d %s", page.Code, page.Body)
	}
	// The module logged the reference server-side.
	if !strings.Contains(k.logs.String(), setup.Subscription.Ref) {
		t.Fatalf("reference was not logged: %s", k.logs.String())
	}
}

// The Meet subscription verification is named apart from the Voice capture state, so
// neither overwrites the other on the health tab or in GET /api/health.
func TestHealthSeparatesMeetSubscriptionFromVoice(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	if r := k.moduleDo("POST", "/api/subscription", nil); r.Code != http.StatusOK {
		t.Fatalf("subscription: %d %s", r.Code, r.Body)
	}
	var state struct {
		VoiceCaptureAvailable bool   `json:"voice_capture_available"`
		Message               string `json:"message"`
		MeetSubscription      string `json:"meet_subscription"`
	}
	health := k.moduleDo("GET", "/api/health", nil)
	if err := json.Unmarshal([]byte(health.Body), &state); err != nil || health.Code != http.StatusOK {
		t.Fatalf("health: %s", health.Body)
	}
	// The subscription is verified while Voice capture stays a separate, unavailable state.
	if state.MeetSubscription != "verified" {
		t.Fatalf("meet subscription: %q", state.MeetSubscription)
	}
	if state.VoiceCaptureAvailable {
		t.Fatalf("voice capture state changed with the subscription: %v", state.VoiceCaptureAvailable)
	}
	if !strings.HasPrefix(state.Message, "Voice capture") {
		t.Fatalf("voice message: %q", state.Message)
	}
	page := k.Tab(coretest.Admin, "phone-google", "health", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Meet subscription: verified") ||
		!strings.Contains(page.Body, "Voice capture isn't available") {
		t.Fatalf("health tab: %s", page.Body)
	}
}
