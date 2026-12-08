package acceptance

import (
	"context"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
)

// The phone module maps a call or meeting to a firm user by provider_user_id, using the
// ids staff_mapping lists. Voice actors, Meet participants and the Directory must agree.
func TestStaffIdentityMatchesStaffMapping(t *testing.T) {
	k := newKit(t)

	// staff_mapping reads every Directory page (the fake pages by two).
	out := k.consumerCall("phone.provider.v1", "staff_mapping", map[string]any{})
	if ok, _ := out["ok"].(bool); !ok {
		t.Fatalf("staff_mapping: %#v", out)
	}
	users, _ := out["result"].(map[string]any)["users"].([]any)
	ids := map[string]string{}
	for _, u := range users {
		row := u.(map[string]any)
		ids[row["email"].(string)] = row["provider_user_id"].(string)
	}
	if len(ids) != 3 {
		t.Fatalf("staff_mapping returned %d users, want every Directory page: %#v", len(ids), users)
	}
	jordan := ids["jordan.testwell@example.com"]
	if jordan == "" {
		t.Fatal("staff_mapping has no Jordan Testwell")
	}

	// A Voice call carries the same id as the mapping.
	k.fake.PutVoice(googlefake.VoiceActivity{ID: "identity-call", Actor: "jordan.testwell@example.com", EventName: "call_placed", Time: time.Now().UTC().Format(time.RFC3339), Source: "+15555550111", Dest: "+15555550123", Duration: 60000})
	mustOK(t, k.moduleDo("POST", "/api/voice/sync", nil).Body)

	// A booked Meet conference: participants carry the mapping id and firm email,
	// and the meeting carries its booked start and length.
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	link := k.consumerCall("meetings.provider.v1", "create_meeting_link", map[string]any{
		"calendar_event_id":     "00000000-0000-4000-8000-0000000000a1",
		"topic":                 "Sample v. Placeholder consult",
		"start":                 start.Format(time.RFC3339),
		"duration_minutes":      30,
		"host_provider_user_id": jordan,
	})
	if ok, _ := link["ok"].(bool); !ok {
		t.Fatalf("create_meeting_link: %#v", link)
	}
	code := link["result"].(map[string]any)["provider_meeting_id"].(string)
	k.fake.PutConference(googlefake.Conference{
		Name:        "identity-conference",
		MeetingCode: code,
		StartTime:   start.Add(2 * time.Minute).Format(time.RFC3339),
		EndTime:     start.Add(2*time.Minute + 29*time.Minute + 10*time.Second).Format(time.RFC3339),
		Participants: []googlefake.Participant{
			{Name: "p-jordan", DisplayName: "Jordan Testwell", User: jordan},
			{Name: "p-guest", DisplayName: "Avery Sample"},
		},
	})
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": "identity-conference"}).Body)
	_ = k.server.Reconcile(context.Background())
	k.drain()

	st := k.fixture()
	st.mu.Lock()
	defer st.mu.Unlock()
	var sawCall, sawStaff, sawGuest, sawEnded bool
	for _, ev := range st.events {
		data, _ := ev["data"].(map[string]any)
		switch fmtAction(ev) {
		case "phone.provider.v1.call.completed":
			sawCall = true
			if data["provider_user_id"] != jordan {
				t.Fatalf("call provider_user_id %v, want %s", data["provider_user_id"], jordan)
			}
		case "meetings.provider.v1.meeting.participant":
			switch data["participant_id"] {
			case "conferenceRecords/identity-conference/participants/p-jordan":
				sawStaff = true
				if data["provider_user_id"] != jordan || data["email"] != "jordan.testwell@example.com" {
					t.Fatalf("staff participant: %#v", data)
				}
			case "conferenceRecords/identity-conference/participants/p-guest":
				sawGuest = true
				if data["provider_user_id"] != "" || data["email"] != nil || data["display_name"] != "Avery Sample" {
					t.Fatalf("guest participant: %#v", data)
				}
			}
		case "meetings.provider.v1.meeting.ended":
			sawEnded = true
			if data["scheduled_start_at"] != start.Format(time.RFC3339) || data["duration_minutes"] != float64(30) || data["host_provider_user_id"] != jordan {
				t.Fatalf("meeting.ended: %#v", data)
			}
		}
	}
	if !sawCall || !sawStaff || !sawGuest || !sawEnded {
		t.Fatalf("missing events: call=%v staff=%v guest=%v ended=%v", sawCall, sawStaff, sawGuest, sawEnded)
	}
}
