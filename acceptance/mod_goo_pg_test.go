package acceptance

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-GOO-01 Create meeting link writes Meet conference data on the fake calendar
// entry and returns the join address.
func TestMODGOO01CreateMeetingLink(t *testing.T) {
	k := newKit(t)
	cal := k.Admin.Do("POST", "/api/v1/calendar-events", map[string]any{
		"title":     "Sample v. Placeholder consult",
		"kind":      "client_meeting",
		"starts_at": time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		"ends_at":   time.Now().UTC().Add(25 * time.Hour).Format(time.RFC3339),
		"matter_id": k.Open,
	})
	if cal.Code != http.StatusCreated && cal.Code != http.StatusOK {
		t.Fatalf("create calendar event: %d %s", cal.Code, cal.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(cal.Body), &created); err != nil || created.ID == "" {
		t.Fatalf("calendar event body: %s", cal.Body)
	}
	out := k.consumerCall("meetings.provider.v1", "create_meeting_link", map[string]any{
		"calendar_event_id":     created.ID,
		"topic":                 "Sample v. Placeholder consult",
		"start":                 time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		"duration_minutes":      30,
		"host_provider_user_id": "g-user-jordan",
	})
	if ok, _ := out["ok"].(bool); !ok {
		t.Fatalf("create_meeting_link not ok: %#v", out)
	}
	res, _ := out["result"].(map[string]any)
	join, _ := res["join_url"].(string)
	meetingID, _ := res["provider_meeting_id"].(string)
	if join == "" || meetingID == "" {
		t.Fatalf("missing join/meeting id: %#v", res)
	}
	// Fake calendar entry must hold Meet conference data.
	ev, ok := k.fake.Event(strings.ReplaceAll(created.ID, "-", ""))
	if !ok || ev.ConferenceData == nil || len(ev.ConferenceData.EntryPoints) == 0 {
		t.Fatalf("fake calendar missing conference data: %#v", ev)
	}
	if ev.ConferenceData.EntryPoints[0].URI != join {
		t.Fatalf("join mismatch: calendar=%s result=%s", ev.ConferenceData.EntryPoints[0].URI, join)
	}
}

// MOD-GOO-02 A fake conference record with two participants and a transcript becomes
// meeting.ended, two participants and a transcript the phone module files.
func TestMODGOO02ConferenceToMeetingEvents(t *testing.T) {
	k := newKit(t)
	confID := "conf-sample-001"
	k.fake.PutConference(googlefake.Conference{
		Name:        confID,
		MeetingCode: "abc-defg-hij",
		StartTime:   time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		EndTime:     time.Now().UTC().Format(time.RFC3339),
		Participants: []googlefake.Participant{
			{Name: "p1", Email: "avery.sample@example.com", DisplayName: "Avery Sample", User: "g-user-avery"},
			{Name: "p2", Email: "jordan.testwell@example.com", DisplayName: "Jordan Testwell", User: "g-user-jordan"},
		},
		Transcript: "Avery Sample: Hello.\nJordan Testwell: Welcome to the consult.",
	})
	r := k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": confID})
	if r.Code != http.StatusOK {
		t.Fatalf("ingest: %d %s", r.Code, r.Body)
	}
	_ = k.server.Reconcile(context.Background())
	delivered := k.DeliverEvents()
	if delivered < 1 {
		t.Fatalf("expected contract event deliveries, got %d", delivered)
	}
	st := k.fixture()
	for k.DeliverEvents() != 0 {
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	var ended, parts int
	for _, ev := range st.events {
		action := fmtAction(ev)
		switch {
		case strings.Contains(action, "meeting.ended"):
			ended++
		case strings.Contains(action, "meeting.participant"):
			parts++
		}
	}
	if ended < 1 {
		t.Fatalf("missing meeting.ended; events=%d", len(st.events))
	}
	if parts < 2 {
		t.Fatalf("want 2 participants, got %d; events=%#v", parts, st.events)
	}
	if len(st.filed) < 1 || !strings.Contains(st.filed[0], "Avery Sample") {
		t.Fatalf("phone fixture did not file transcript: %#v", st.filed)
	}
}

// MOD-GOO-03 Fake Voice log events become calls; without them, click-to-call works and
// health says Voice capture isn't available.
func TestMODGOO03VoiceAndClickToCall(t *testing.T) {
	k := newKit(t)
	k.fake.PutVoice(googlefake.VoiceActivity{
		ID:        "voice-1",
		Actor:     "jordan.testwell@example.com",
		EventName: "call_placed",
		Time:      time.Now().UTC().Format(time.RFC3339),
		Source:    "+15555550111",
		Dest:      "+15555550123",
		Duration:  60000,
	})
	r := k.moduleDo("POST", "/api/voice/sync", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("voice sync: %d %s", r.Code, r.Body)
	}
	_ = k.server.Reconcile(context.Background())
	_ = k.DeliverEvents()
	st := k.fixture()
	for k.DeliverEvents() != 0 {
	}
	st.mu.Lock()
	gotCall := false
	for _, ev := range st.events {
		if strings.Contains(fmtAction(ev), "call.completed") {
			gotCall = true
		}
	}
	st.mu.Unlock()
	if !gotCall {
		t.Fatalf("missing call.completed; body=%s events=%d", r.Body, len(st.events))
	}

	// Without Voice capture: click-to-call still works; health says so.

	k.fake.SetVoiceAvailable(false)
	_ = k.moduleDo("POST", "/api/voice/sync", nil)
	health := k.moduleDo("GET", "/api/health", nil)
	if health.Code != http.StatusOK || !strings.Contains(health.Body, "Voice capture isn't available") {
		t.Fatalf("health: %d %s", health.Code, health.Body)
	}
	page := k.Tab(coretest.Admin, "phone-google", "health", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Voice capture isn't available") {
		t.Fatalf("health tab: %d %s", page.Code, page.Body)
	}
	ctc := k.moduleDo("GET", "/api/click-to-call?to=%2B15555550123", nil)
	if ctc.Code != http.StatusOK || !strings.Contains(ctc.Body, "voice.google.com") {
		t.Fatalf("click-to-call: %d %s", ctc.Code, ctc.Body)
	}
}

// MOD-GOO-04 No test reaches a Google host.
func TestMODGOO04NoGoogleHost(t *testing.T) {
	k := newKit(t)
	cli := phonegoogle.GuardedClient(nil)
	for _, host := range []string{
		"https://www.googleapis.com/",
		"https://admin.googleapis.com/",
		"https://meet.googleapis.com/",
		"https://oauth2.googleapis.com/token",
		"https://voice.google.com/",
	} {
		_, err := cli.Get(host)
		if err == nil || !strings.Contains(err.Error(), "refusing Google host") {
			t.Fatalf("%s: want refuse, got %v", host, err)
		}
	}
	// Acceptance suite itself only talks to the local fake + coretest loopback.
	if !strings.HasPrefix(k.fake.URL(), "http://127.0.0.1") && !strings.HasPrefix(k.fake.URL(), "http://localhost") {
		t.Fatalf("fake is not loopback: %s", k.fake.URL())
	}
}

func fmtAction(ev map[string]any) string {
	a, _ := ev["event"].(string)
	contract, _ := ev["contract"].(string)
	return contract + "." + a
}
