package acceptance

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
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

// F05 end-to-end HTML form regression: submitting POST /setup/subscription for missing
// configuration, invalid subscription, unexpected Google failure, and recovery always
// answers with HTML (never raw JSON or provider bodies), preserves valid configured
// fields, and persists status and next action across reload.
func TestSetupSubscriptionFormErrorsPreserveFieldsAndNeverRenderJSON(t *testing.T) {
	k := newKit(t)
	token := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	submitForm := func() coretest.Resp {
		t.Helper()
		page := k.Admin.Do("GET", phonegoogle.Prefix+"/setup", nil, "X-Togavsu-Context-Token", token)
		if page.Code != http.StatusOK {
			t.Fatalf("get setup: %d %s", page.Code, page.Body)
		}
		match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page.Body)
		if len(match) != 2 {
			t.Fatalf("setup form CSRF token missing: %s", page.Body)
		}
		csrf := html.UnescapeString(match[1])
		path := phonegoogle.Prefix + "/setup/subscription?" + url.Values{"context": {token}}.Encode()
		return k.Admin.Do("POST", path, url.Values{"csrf": {csrf}}, "X-CSRF-Token", "")
	}

	// 1. Missing configuration: blank topic, valid target list preserved.
	k.setSetting("workspace_events_topic", "")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	missing := submitForm()
	if missing.Code != http.StatusUnprocessableEntity || missing.JSON != nil {
		t.Fatalf("missing config form: code=%d json=%v body=%s", missing.Code, missing.JSON, missing.Body)
	}
	for _, want := range []string{"Needs setup", "workspace_events_topic", "//meet.googleapis.com/spaces/synthetic", "Fill in the missing settings above"} {
		if !strings.Contains(missing.Body, want) {
			t.Fatalf("missing config form missing %q: %s", want, missing.Body)
		}
	}
	reloaded := k.moduleDo("GET", "/setup", nil)
	if reloaded.Code != http.StatusOK || !strings.Contains(reloaded.Body, "Needs setup") ||
		!strings.Contains(reloaded.Body, "//meet.googleapis.com/spaces/synthetic") {
		t.Fatalf("missing config reload: %d %s", reloaded.Code, reloaded.Body)
	}

	// 2. Invalid subscription: valid topic preserved, malformed targets explained.
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", "not-json")
	invalid := submitForm()
	if invalid.Code != http.StatusUnprocessableEntity || invalid.JSON != nil {
		t.Fatalf("invalid config form: code=%d json=%v body=%s", invalid.Code, invalid.JSON, invalid.Body)
	}
	for _, want := range []string{"Needs a fix", "workspace_events_targets", "projects/synthetic/topics/meet", "Fix the listed settings above"} {
		if !strings.Contains(invalid.Body, want) {
			t.Fatalf("invalid config form missing %q: %s", want, invalid.Body)
		}
	}
	reloaded = k.moduleDo("GET", "/setup", nil)
	if reloaded.Code != http.StatusOK || !strings.Contains(reloaded.Body, "Needs a fix") ||
		!strings.Contains(reloaded.Body, "projects/synthetic/topics/meet") {
		t.Fatalf("invalid config reload: %d %s", reloaded.Code, reloaded.Body)
	}

	// 3. Unexpected Google failure: safe diagnostic ref shown, raw provider body never rendered.
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	k.fake.SetSubscriptionFailure(true)
	failed := submitForm()
	if failed.Code != http.StatusBadGateway || failed.JSON != nil {
		t.Fatalf("upstream failure form: code=%d json=%v body=%s", failed.Code, failed.JSON, failed.Body)
	}
	if !strings.Contains(failed.Body, "Google could not be reached") || !strings.Contains(failed.Body, "pg-sub-") {
		t.Fatalf("upstream failure form missing status or ref: %s", failed.Body)
	}
	if strings.Contains(failed.Body, "synthetic provider detail") {
		t.Fatalf("upstream failure form leaked provider body: %s", failed.Body)
	}
	health := k.Tab(coretest.Admin, "phone-google", "health", "")
	if health.Code != http.StatusOK || !strings.Contains(health.Body, "Meet subscription: Google could not be reached") ||
		!strings.Contains(health.Body, "Voice capture isn't available") {
		t.Fatalf("health during upstream failure: %s", health.Body)
	}

	// 4. Recovery: successful verification persists and clears prior failure state.
	k.fake.SetSubscriptionFailure(false)
	ok := submitForm()
	if ok.Code != http.StatusOK || ok.JSON != nil {
		t.Fatalf("recovery form: code=%d json=%v body=%s", ok.Code, ok.JSON, ok.Body)
	}
	if !strings.Contains(ok.Body, "Verified") || strings.Contains(ok.Body, "pg-sub-") {
		t.Fatalf("recovery form did not clear failure: %s", ok.Body)
	}
	reloaded = k.moduleDo("GET", "/setup", nil)
	if reloaded.Code != http.StatusOK || !strings.Contains(reloaded.Body, "Verified") ||
		!strings.Contains(reloaded.Body, "projects/synthetic/topics/meet") ||
		!strings.Contains(reloaded.Body, "//meet.googleapis.com/spaces/synthetic") {
		t.Fatalf("recovery reload: %d %s", reloaded.Code, reloaded.Body)
	}
}

// Changing or clearing subscription settings after a prior verification invalidates
// the persisted result so unchecked settings are never shown as verified.
func TestSubscriptionSettingsChangeInvalidatesPriorVerification(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	if r := k.moduleDo("POST", "/api/subscription", nil); r.Code != http.StatusOK {
		t.Fatalf("initial verify: %d %s", r.Code, r.Body)
	}

	// Changing targets to a new unchecked space invalidates the prior verified state.
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/new-unchecked"]`)
	api := k.moduleDo("GET", "/api/setup", nil)
	var setup struct {
		Subscription struct {
			Status     string   `json:"status"`
			NextAction string   `json:"next_action"`
			CheckedAt  *string  `json:"checked_at"`
			Topic      string   `json:"topic"`
			Targets    []string `json:"targets"`
		} `json:"subscription"`
	}
	if api.Code != http.StatusOK || json.Unmarshal([]byte(api.Body), &setup) != nil {
		t.Fatalf("api setup after target change: %d %s", api.Code, api.Body)
	}
	if setup.Subscription.Status != "unverified" || setup.Subscription.CheckedAt != nil ||
		!strings.Contains(setup.Subscription.NextAction, "Settings changed") ||
		len(setup.Subscription.Targets) != 1 || setup.Subscription.Targets[0] != "//meet.googleapis.com/spaces/new-unchecked" {
		t.Fatalf("expected unverified state for new target: %+v", setup.Subscription)
	}
	page := k.moduleDo("GET", "/setup", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Not verified yet") ||
		strings.Contains(page.Body, "All targets are subscribed") ||
		!strings.Contains(page.Body, "//meet.googleapis.com/spaces/new-unchecked") {
		t.Fatalf("setup tab after target change: %d %s", page.Code, page.Body)
	}
	health := k.moduleDo("GET", "/api/health", nil)
	if health.Code != http.StatusOK || !strings.Contains(health.Body, `"meet_subscription":"not verified yet"`) {
		t.Fatalf("health after target change: %d %s", health.Code, health.Body)
	}

	// Clearing configuration after a prior verification also leaves it unverified.
	k.configureWorkspace()
	if r := k.moduleDo("POST", "/api/subscription", nil); r.Code != http.StatusOK {
		t.Fatalf("re-verify: %d %s", r.Code, r.Body)
	}
	k.setSetting("workspace_events_topic", "")
	k.setSetting("workspace_events_targets", "[]")
	cleared := k.moduleDo("GET", "/api/setup", nil)
	if cleared.Code != http.StatusOK || json.Unmarshal([]byte(cleared.Body), &setup) != nil ||
		setup.Subscription.Status != "unverified" || strings.Contains(cleared.Body, "All targets are subscribed") {
		t.Fatalf("cleared settings kept verified state: %d %s", cleared.Code, cleared.Body)
	}
}
