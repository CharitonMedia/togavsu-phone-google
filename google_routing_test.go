package phonegoogle

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
)

func TestProductionRoutingUsesGoogleHosts(t *testing.T) {
	g := &googleClient{s: New(Config{})}
	for path, want := range map[string]string{
		"/calendar/v3/calendars/primary/events":                   "https://www.googleapis.com/calendar/v3/calendars/primary/events",
		"/v2/conferenceRecords/synthetic":                         "https://meet.googleapis.com/v2/conferenceRecords/synthetic",
		"/v2/spaces/synthetic":                                    "https://meet.googleapis.com/v2/spaces/synthetic",
		"/admin/reports/v1/activity/users/all/applications/voice": "https://admin.googleapis.com/admin/reports/v1/activity/users/all/applications/voice",
		"/admin/directory/v1/users":                               "https://admin.googleapis.com/admin/directory/v1/users",
		"/v1/projects/synthetic/subscriptions/meet:pull":          "https://pubsub.googleapis.com/v1/projects/synthetic/subscriptions/meet:pull",
		"/v1/projects/synthetic/subscriptions/meet:acknowledge":   "https://pubsub.googleapis.com/v1/projects/synthetic/subscriptions/meet:acknowledge",
		"/v1/subscriptions":                                       "https://workspaceevents.googleapis.com/v1/subscriptions",
		"/v1/operations/synthetic":                                "https://workspaceevents.googleapis.com/v1/operations/synthetic",
		"/drive/v3/files/synthetic?alt=media":                     "https://www.googleapis.com/drive/v3/files/synthetic?alt=media",
	} {
		if got := g.endpoint(path); got != want {
			t.Fatalf("%s: got %s", path, got)
		}
	}
	// Routing assertions construct strings only: no production HTTP request is made.
	if g.s.c.HTTP.Timeout != 0 {
		t.Fatal("default client sets an unrequested timeout")
	}
	guarded := GuardedClient(&http.Client{})
	if guarded.Timeout != 0 {
		t.Fatal("test client sets an unrequested timeout")
	}
}

func TestWorkspacePushDecoder(t *testing.T) {
	for _, test := range []struct {
		data, event, id string
		valid           bool
	}{
		{`{"conferenceRecord":{"name":"conferenceRecords/synthetic"}}`, "google.workspace.meet.conference.v2.ended", "conferenceRecords/synthetic", true},
		{`{"transcript":{"name":"conferenceRecords/synthetic/transcripts/t1"}}`, "google.workspace.meet.transcript.v2.fileGenerated", "conferenceRecords/synthetic", true},
		{`{"recording":{"name":"conferenceRecords/synthetic/recordings/r1"}}`, "google.workspace.meet.recording.v2.fileGenerated", "conferenceRecords/synthetic", true},
		{`{"subscription":{"name":"subscriptions/synthetic"}}`, "google.workspace.subscription.v1.expirationReminder", "", false},
		{`{"conferenceRecord":{"name":"conferenceRecords/"}}`, "google.workspace.meet.conference.v2.ended", "", false},
	} {
		raw, _ := json.Marshal(map[string]any{"message": map[string]any{"messageId": "synthetic", "data": base64.StdEncoding.EncodeToString([]byte(test.data)), "attributes": map[string]string{"ce-type": test.event}}})
		id, event, ok := decodeWorkspacePush(raw)
		if ok != test.valid || id != test.id || (ok && event != test.event) {
			t.Fatalf("decode %s: %q %q %v", test.event, id, event, ok)
		}
	}
}
