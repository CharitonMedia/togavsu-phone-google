package acceptance

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
)

type contractAnswer struct {
	OK     bool `json:"ok"`
	Result struct {
		Accepted *bool  `json:"accepted"`
		OpenURL  string `json:"open_url"`
	} `json:"result"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func readAnswer(t *testing.T, body string) contractAnswer {
	t.Helper()
	var out contractAnswer
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("contract answer: %v: %s", err, body)
	}
	return out
}

// place_call hands Phone the Google Voice address to open. Google places no call for
// another product, so the answer says the call is not yet accepted and no Google request is made.
func TestPlaceCallReturnsTheGoogleVoiceAddress(t *testing.T) {
	k := newKit(t)
	tokensBefore, callsBefore := k.fake.Counts()
	raw, err := json.Marshal(k.consumerCall("phone.provider.v1", "place_call", map[string]any{"provider_user_id": "g-user-jordan", "to_e164": "+15555550123"}))
	if err != nil {
		t.Fatal(err)
	}
	got := readAnswer(t, string(raw))
	if !got.OK || got.Result.Accepted == nil || *got.Result.Accepted {
		t.Fatalf("place_call must answer ok with accepted false: %s", raw)
	}
	click := k.moduleDo("GET", "/api/click-to-call?to=%2B15555550123", nil)
	var own struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(click.Body), &own); err != nil || own.URL == "" {
		t.Fatalf("click-to-call: %d %s", click.Code, click.Body)
	}
	if got.Result.OpenURL != own.URL {
		t.Fatalf("place_call address %q differs from click-to-call address %q", got.Result.OpenURL, own.URL)
	}
	parsed, err := url.Parse(got.Result.OpenURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "voice.google.com" {
		t.Fatalf("open address must be on voice.google.com: %q", got.Result.OpenURL)
	}
	tokensAfter, callsAfter := k.fake.Counts()
	if tokensAfter != tokensBefore || callsAfter != callsBefore {
		t.Fatalf("place_call reached Google: tokens %d to %d, requests %d to %d", tokensBefore, tokensAfter, callsBefore, callsAfter)
	}
}

func TestPlaceCallRefusesAnInvalidNumber(t *testing.T) {
	k := newKit(t)
	for name, input := range map[string]map[string]any{
		"no-plus":   {"to_e164": "15555550123"},
		"letters":   {"to_e164": "+1555CALLNOW"},
		"too-long":  {"to_e164": "+1555555012345678"},
		"missing":   {},
		"not-text":  {"to_e164": 15555550123},
		"with-path": {"to_e164": "+15555550123/x"},
	} {
		got := readAnswer(t, k.directContract("/contracts/phone/place_call", "invalid-"+name, input, true).Body.String())
		if got.OK || got.Error.Code != "invalid_input" || got.Result.OpenURL != "" {
			t.Fatalf("%s: want invalid_input, got %+v", name, got)
		}
	}
}

func TestPlaceCallRepeatsItsAnswerForOneRequestID(t *testing.T) {
	k := newKit(t)
	input := map[string]any{"to_e164": "+15555550123"}
	first := k.directContract("/contracts/phone/place_call", "same-request", input, true).Body.String()
	second := k.directContract("/contracts/phone/place_call", "same-request", input, true).Body.String()
	if got := readAnswer(t, first); !got.OK || got.Result.OpenURL == "" {
		t.Fatalf("first answer: %s", first)
	}
	var a, b any
	if json.Unmarshal([]byte(first), &a) != nil || json.Unmarshal([]byte(second), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("one request id gave two answers:\n%s\n%s", first, second)
	}
}

func TestSoftphoneStaysUnsupported(t *testing.T) {
	k := newKit(t)
	got := readAnswer(t, k.directContract("/contracts/phone/softphone", "softphone-check", map[string]any{"provider_user_id": "g-user-jordan"}, true).Body.String())
	if got.OK || got.Error.Code != "unsupported" {
		t.Fatalf("softphone must stay unsupported: %+v", got)
	}
}

type deliveredEvent struct {
	contract, event, id string
	data                any
}

func (k *kit) delivered() []deliveredEvent {
	st := k.fixture()
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []deliveredEvent
	for _, ev := range st.events {
		contract, _ := ev["contract"].(string)
		event, _ := ev["event"].(string)
		id, _ := ev["event_id"].(string)
		out = append(out, deliveredEvent{contract, event, id, ev["data"]})
	}
	return out
}

// Events the core accepted while an earlier Phone module refused them are sent once more,
// each under a new event id with the same data. Failed rows stay failed.
func TestLostEventsAreSentAgainOnce(t *testing.T) {
	k := newKit(t)
	k.fake.PutVoice(googlefake.VoiceActivity{
		ID: "voice-resend", Actor: "jordan.testwell@example.com", EventName: "call_placed",
		Time: time.Now().UTC().Format(time.RFC3339), Source: "+15555550111", Dest: "+15555550123", Duration: 60000,
	})
	if r := k.moduleDo("POST", "/api/voice/sync", nil); r.Code != 200 {
		t.Fatalf("voice sync: %d %s", r.Code, r.Body)
	}
	conf := sampleConference("resend-meeting")
	k.fake.PutConference(conf)
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": conf.Name}).Body)
	k.drain()
	before := k.delivered()
	sawCall, sawMeeting := false, false
	for _, ev := range before {
		sawCall = sawCall || ev.contract == "phone.provider.v1" && ev.event == "call.completed"
		sawMeeting = sawMeeting || ev.contract == "meetings.provider.v1"
	}
	if !sawCall || !sawMeeting {
		t.Fatalf("seed needs one sent call and one sent meeting, got %+v", before)
	}
	var sent int
	if err := k.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE sent`).Scan(&sent); err != nil || sent != len(before) {
		t.Fatalf("sent rows %d, delivered %d, %v", sent, len(before), err)
	}
	const failedID, waitingID = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	seed := `INSERT INTO event_outbox(event_key,contract,action,payload,sent,failed,attempts,last_error,created_at,event_id) VALUES($1,'phone.provider.v1','call.completed',$2,false,$3,$4,$5,now(),$6)`
	if _, err := k.db.Exec(seed, "seed:failed", []byte(`{"provider":"phone-google","provider_call_id":"seed-failed"}`), true, 3, "Contract event delivery failed", failedID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.db.Exec(seed, "seed:waiting", []byte(`{"provider":"phone-google","provider_call_id":"seed-waiting"}`), false, 0, "", waitingID); err != nil {
		t.Fatal(err)
	}

	queued, err := k.server.ResendLostEvents(context.Background())
	if err != nil || queued != len(before) {
		t.Fatalf("resend queued %d of %d: %v", queued, len(before), err)
	}
	k.drain()
	after := k.delivered()
	if len(after) != 2*len(before)+1 {
		t.Fatalf("want every sent event again plus the waiting one: before %d, after %d", len(before), len(after))
	}
	again := after[len(before):]
	oldIDs := map[string]bool{}
	for _, ev := range before {
		oldIDs[ev.id] = true
	}
	for _, old := range before {
		found := false
		for _, ev := range again {
			if ev.contract == old.contract && ev.event == old.event && reflect.DeepEqual(ev.data, old.data) {
				if oldIDs[ev.id] || len(ev.id) != len(failedID) {
					t.Fatalf("%s %s was sent again under an old or missing event id %q", old.contract, old.event, ev.id)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("%s %s was not sent again with the same data", old.contract, old.event)
		}
	}
	waiting := 0
	for _, ev := range again {
		if ev.id == failedID {
			t.Fatal("the failed row was sent")
		}
		if ev.id == waitingID {
			waiting++
		}
	}
	if waiting != 1 {
		t.Fatalf("the waiting row must be sent once under its own event id, got %d", waiting)
	}
	var failed, failedSent bool
	var attempts int
	var id string
	if err := k.db.QueryRow(`SELECT failed,sent,attempts,event_id::text FROM event_outbox WHERE event_key='seed:failed'`).Scan(&failed, &failedSent, &attempts, &id); err != nil {
		t.Fatal(err)
	}
	if !failed || failedSent || attempts != 3 || id != failedID {
		t.Fatalf("the failed row changed: failed=%v sent=%v attempts=%d id=%s", failed, failedSent, attempts, id)
	}

	// The resend is recorded, so it never runs twice.
	queued, err = k.server.ResendLostEvents(context.Background())
	if err != nil || queued != 0 {
		t.Fatalf("second resend queued %d: %v", queued, err)
	}
	k.drain()
	if n := len(k.delivered()); n != len(after) {
		t.Fatalf("second resend delivered %d more events", n-len(after))
	}
}
