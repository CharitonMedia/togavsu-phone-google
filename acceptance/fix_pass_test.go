package acceptance

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func (k *kit) directContract(path, id string, input any, valid bool) *httptest.ResponseRecorder {
	raw, err := json.Marshal(map[string]any{"request_id": id, "input": input})
	if err != nil {
		k.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	if valid {
		req.Header = modulekit.SignWebhookHeaders(k.secret, time.Now().Add(time.Duration(k.offset.Load())*time.Second), raw)
	}
	rec := httptest.NewRecorder()
	k.handler.ServeHTTP(rec, req)
	return rec
}
func mustOK(t *testing.T, body string) {
	t.Helper()
	var out struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal([]byte(body), &out) != nil || !out.OK {
		t.Fatalf("operation failed: %s", body)
	}
}
func (k *kit) drain() {
	_ = k.server.Reconcile(context.Background())
	for k.DeliverEvents() != 0 {
	}
}
func (k *kit) eventCount(action string) int {
	k.fixture().mu.Lock()
	defer k.fixture().mu.Unlock()
	n := 0
	for _, ev := range k.fixture().events {
		if strings.HasSuffix(fmtAction(ev), "."+action) {
			n++
		}
	}
	return n
}

func TestGoogleSignInModesCacheExpiryAnd401(t *testing.T) {
	for _, mode := range []string{"oauth", "service_account"} {
		t.Run(mode, func(t *testing.T) {
			k := newKit(t)
			if mode == "service_account" {
				k.setSetting("auth_mode", mode)
				k.setSetting("service_account_json", k.fake.ServiceAccountJSON())
				k.setSetting("impersonate_user", "jordan.testwell@example.com")
			}
			call := func(id string) {
				mustOK(t, k.directContract("/contracts/phone/staff_mapping", id, map[string]any{}, true).Body.String())
			}
			call("first")
			call("second")
			tokens, _ := k.fake.Counts()
			if tokens != 1 {
				t.Fatalf("cache: %d token requests", tokens)
			}
			k.fake.RejectNext()
			call("forced")
			tokens, _ = k.fake.Counts()
			if tokens != 2 {
				t.Fatalf("401 refresh: %d token requests", tokens)
			}
			k.offset.Add(3541)
			call("before-expiry")
			tokens, _ = k.fake.Counts()
			if tokens != 3 {
				t.Fatalf("pre-expiry refresh: %d token requests", tokens)
			}
			k.offset.Add(3600)
			call("expired")
			tokens, _ = k.fake.Counts()
			if tokens != 4 {
				t.Fatalf("expired refresh: %d token requests", tokens)
			}
			if strings.Contains(k.logs.String(), k.fake.Token()) {
				t.Fatal("access token leaked to logs")
			}
		})
	}
}
func TestViewerAuthorizationAndClickToCallValidation(t *testing.T) {
	k := newKit(t)
	for _, path := range []string{"/setup", "/health", "/api/setup", "/api/health", "/api/click-to-call"} {
		rec := httptest.NewRecorder()
		k.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 401 {
			t.Fatalf("%s without token: %d", path, rec.Code)
		}
	}
	// openapi.json describes calls and holds no firm data, so the core and agents read it without a token.
	doc := httptest.NewRecorder()
	k.handler.ServeHTTP(doc, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if doc.Code != 200 || !strings.Contains(doc.Body.String(), `"operationId"`) {
		t.Fatalf("openapi.json without token: %d %s", doc.Code, doc.Body)
	}
	for _, role := range []string{coretest.Attorney, coretest.Staff, coretest.Accountant, coretest.ClientRole} {
		tok := k.ContextFor(role, phonegoogle.ID, "")
		for _, path := range []string{"/setup", "/health", "/api/setup", "/api/health", "/api/voice/sync", "/api/meetings/ingest", "/api/subscription"} {
			method := http.MethodGet
			if strings.HasPrefix(path, "/api/") && path != "/api/health" && path != "/api/setup" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("X-Togavsu-Context-Token", tok)
			rec := httptest.NewRecorder()
			k.handler.ServeHTTP(rec, req)
			if rec.Code != 403 {
				t.Fatalf("%s %s: %d", role, path, rec.Code)
			}
		}
	}
	page := k.moduleDo("GET", "/setup", nil)
	if page.Code != 200 || !strings.Contains(page.Body, "static/style.css") || !strings.Contains(page.Body, "calendar.events") {
		t.Fatalf("setup: %d %s", page.Code, page.Body)
	}
	for _, to := range []string{"abc", "%2B0123", "%2B1555555012300000000", "%2B1555%0Aevil"} {
		r := k.moduleDo("GET", "/api/click-to-call?to="+to, nil)
		if r.Code != 422 {
			t.Fatalf("invalid phone accepted: %d", r.Code)
		}
	}
	tok := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	refused := k.Admin.Do("POST", phonegoogle.Prefix+"/api/subscription", url.Values{"csrf": {"bad"}}, "X-Togavsu-Context-Token", tok, "X-CSRF-Token", "")
	if refused.Code != http.StatusForbidden || refused.JSON["code"] != "csrf_required" {
		t.Fatalf("missing CSRF: %d %s", refused.Code, refused.Body)
	}
}
func TestContractSignatureReplayRaceAndRetry(t *testing.T) {
	k := newKit(t)
	bad := k.directContract("/contracts/phone/staff_mapping", "bad", map[string]any{}, false)
	if !strings.Contains(bad.Body.String(), "not_allowed") {
		t.Fatal("invalid contract signature accepted")
	}
	_, calls := k.fake.Counts()
	if calls != 0 {
		t.Fatal("bad signature called Google")
	}
	const count = 8
	var wg sync.WaitGroup
	results := make(chan string, count)
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- k.directContract("/contracts/phone/staff_mapping", "same-request", map[string]any{}, true).Body.String()
		}()
	}
	wg.Wait()
	close(results)
	first := ""
	for body := range results {
		mustOK(t, body)
		if first == "" {
			first = body
		}
		if body != first {
			t.Fatal("request replay changed result")
		}
	}
	// One staff_mapping run reads the fake Directory's two pages; eight racing copies
	// of the same request must still make exactly one run.
	const directoryPages = 2
	_, calls = k.fake.Counts()
	if calls != directoryPages {
		t.Fatalf("race made %d Google calls, want one run of %d", calls, directoryPages)
	}
	// Unavailable is retryable and never becomes a permanent request result.
	k.setSetting("oauth_refresh_token", "")
	k.offset.Add(3600)
	failed := k.directContract("/contracts/phone/staff_mapping", "retry", map[string]any{}, true)
	if !strings.Contains(failed.Body.String(), "unavailable") {
		t.Fatal("expected unavailable")
	}
	for key, value := range k.fake.OAuthSettings() {
		k.setSetting(key, value)
	}
	mustOK(t, k.directContract("/contracts/phone/staff_mapping", "retry", map[string]any{}, true).Body.String())
	// Result persistence failure is unavailable, not an apparent successful response.
	if _, err := k.db.Exec(`CREATE FUNCTION fail_result_save() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic'; END $$; CREATE TRIGGER fail_result BEFORE UPDATE ON contract_results FOR EACH ROW EXECUTE FUNCTION fail_result_save()`); err != nil {
		t.Fatal(err)
	}
	saved := k.directContract("/contracts/phone/softphone", "save-failure", map[string]any{}, true)
	if !strings.Contains(saved.Body.String(), "unavailable") {
		t.Fatalf("save failure: %s", saved.Body.String())
	}
}
func sampleConference(id string) googlefake.Conference {
	return googlefake.Conference{Name: id, MeetingCode: "abc-defg-hij", StartTime: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), EndTime: time.Now().UTC().Format(time.RFC3339), Participants: []googlefake.Participant{{Name: "avery", DisplayName: "Avery Sample", User: "g-user-avery", JoinTime: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339), LeaveTime: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)}, {Name: "jordan", DisplayName: "Jordan Testwell", User: "g-user-jordan"}}, Transcript: "Avery Sample: Hello.\nJordan Testwell: Welcome.", Recording: []byte("synthetic video bytes")}
}
func (k *kit) push(id, conference, eventType, jwt string) *httptest.ResponseRecorder {
	inner, _ := json.Marshal(map[string]any{"conferenceRecord": map[string]string{"name": "conferenceRecords/" + conference}})
	raw, _ := json.Marshal(map[string]any{"message": map[string]any{"messageId": id, "data": base64.StdEncoding.EncodeToString(inner), "attributes": map[string]string{"ce-type": eventType}}})
	req := httptest.NewRequest("POST", "/hooks/workspace-events", bytes.NewReader(raw))
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	rec := httptest.NewRecorder()
	k.handler.ServeHTTP(rec, req)
	return rec
}
func TestWorkspaceOIDCStoredPushRetryDedupeRecordingAndRenewal(t *testing.T) {
	k := newKit(t)
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	k.setSetting("workspace_events_audience", "https://example.com/hooks/phone-google/workspace-events")
	k.setSetting("workspace_events_service_account_email", "pubsub@example.com")
	mustOK(t, k.moduleDo("POST", "/api/subscription", nil).Body)
	k.fake.SetPageSize(1)
	conf := sampleConference("synthetic-conf")
	k.fake.PutConference(conf)
	jwt := k.fake.PushJWT("https://example.com/hooks/phone-google/workspace-events", "pubsub@example.com")
	for _, bad := range []string{"", jwt + "bad", k.fake.PushJWT("wrong", "pubsub@example.com"), k.fake.PushJWT("https://example.com/hooks/phone-google/workspace-events", "wrong@example.com")} {
		r := k.push("bad", conf.Name, "google.workspace.meet.conference.v2.ended", bad)
		if r.Code != 401 {
			t.Fatalf("invalid JWT: %d", r.Code)
		}
	}
	_, calls := k.fake.Counts()
	if calls != 1 {
		t.Fatalf("invalid pushes made Google API calls: %d", calls)
	}
	var dismissed int
	if err := k.db.QueryRow(`SELECT count(*) FROM workspace_pushes WHERE dismissed`).Scan(&dismissed); err != nil || dismissed < 1 {
		t.Fatal("bad JWT push not stored dismissed")
	}
	k.fake.SetConferenceFailure(true)
	r := k.push("retry-notice", conf.Name, "google.workspace.meet.conference.v2.ended", jwt)
	if r.Code != 200 {
		t.Fatalf("stored failure was not acknowledged: %d", r.Code)
	}
	var processed bool
	if err := k.db.QueryRow(`SELECT processed FROM workspace_pushes WHERE message_id='retry-notice'`).Scan(&processed); err != nil || processed {
		t.Fatal("failed notice lost retry state")
	}
	if strings.Contains(k.logs.String(), "secret body") {
		t.Fatal("upstream response leaked to logs")
	}
	k.fake.SetConferenceFailure(false)
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	k.drain()
	_, calls = k.fake.Counts()
	r = k.push("retry-notice", conf.Name, "google.workspace.meet.conference.v2.ended", jwt)
	if r.Code != 200 {
		t.Fatal("duplicate notice rejected")
	}
	_, after := k.fake.Counts()
	if after != calls {
		t.Fatal("duplicate message called Google")
	}
	// A different Pub/Sub id for the same conference must not duplicate emitted events.
	r = k.push("replayed-conference", conf.Name, "google.workspace.meet.conference.v2.ended", jwt)
	if r.Code != 200 {
		t.Fatal("conference replay failed")
	}
	k.drain()
	if k.eventCount("meeting.ended") != 1 || k.eventCount("meeting.participant") != 2 || k.eventCount("meeting.recording.ready") != 1 {
		t.Fatalf("dedupe counts: ended %d participant %d recording %d", k.eventCount("meeting.ended"), k.eventCount("meeting.participant"), k.eventCount("meeting.recording.ready"))
	}
	r = k.push("started", conf.Name, "google.workspace.meet.conference.v2.started", jwt)
	if r.Code != 200 {
		t.Fatal("started failed")
	}
	k.drain()
	if k.eventCount("meeting.started") != 1 {
		t.Fatal("missing started event")
	}
	st := k.fixture()
	st.mu.Lock()
	var ref string
	for _, ev := range st.events {
		if strings.HasSuffix(fmtAction(ev), "meeting.recording.ready") {
			data := ev["data"].(map[string]any)
			refs := data["recording_refs"].([]any)
			if len(refs) != 1 {
				t.Fatal("recording ref missing")
			}
			rec := refs[0].(map[string]any)
			if rec["kind"] != "video" {
				t.Fatal("recording kind")
			}
			ref = rec["ref"].(string)
		}
	}
	st.mu.Unlock()
	small := k.consumerCall("meetings.provider.v1", "artifact", map[string]any{"ref": ref})
	if small["ok"] != true || small["result"].(map[string]any)["bytes_base64"] != base64.StdEncoding.EncodeToString(conf.Recording) {
		t.Fatalf("small recording through real core: %#v", small)
	}
	artifact := k.directContract("/contracts/meetings/artifact", "recording-download", map[string]any{"ref": ref}, true)
	mustOK(t, artifact.Body.String())
	if !strings.Contains(artifact.Body.String(), base64.StdEncoding.EncodeToString(conf.Recording)) {
		t.Fatalf("recording bytes missing: %s", artifact.Body.String())
	}
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/settings/modules.contract_call_max_bytes", map[string]any{"value": 32})
	oversized := k.directContract("/contracts/meetings/artifact", "recording-too-large", map[string]any{"ref": ref}, true)
	if !strings.Contains(oversized.Body.String(), "too_large") {
		t.Fatalf("oversize: %s", oversized.Body.String())
	}
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/settings/modules.contract_call_max_bytes", map[string]any{"value": 1 << 20})
	conf.Recording = nil
	k.fake.PutConference(conf)
	expired := k.directContract("/contracts/meetings/artifact", "recording-expired", map[string]any{"ref": ref}, true)
	if !strings.Contains(expired.Body.String(), "expired") {
		t.Fatalf("expired: %s", expired.Body.String())
	}
	if _, err := k.db.Exec(`UPDATE workspace_subscription SET expires_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k.fake.SubscriptionCount() != 2 {
		t.Fatal("subscription not renewed")
	}
}
func TestVoiceOutboxRetrySyncDedupeAndMappings(t *testing.T) {
	k := newKit(t)
	names := []struct {
		name, direction, result string
		vm                      bool
	}{{"call_placed", "outbound", "connected", false}, {"call_received", "inbound", "connected", false}, {"call_missed", "inbound", "missed", false}, {"voicemail_received", "inbound", "voicemail", true}}
	for i, tc := range names {
		k.fake.PutVoice(googlefake.VoiceActivity{ID: fmt.Sprint(i), Time: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), Actor: "jordan.testwell@example.com", EventName: tc.name, Source: "+15555550111", Dest: "+15555550123", Duration: 60000})
	}
	k.failPush.Store(true)
	r := k.moduleDo("POST", "/api/voice/sync", nil)
	mustOK(t, r.Body)
	_ = k.server.Reconcile(context.Background())
	var pending int
	if err := k.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE NOT sent`).Scan(&pending); err != nil || pending == 0 {
		t.Fatal("failed push lost outbox")
	}
	mustOK(t, k.moduleDo("POST", "/api/voice/sync", nil).Body)
	mustOK(t, k.moduleDo("POST", "/api/voice/sync", nil).Body)
	k.drain()
	if k.eventCount("call.completed") != len(names) || k.eventCount("voicemail.ready") != 1 {
		t.Fatal("Voice retry duplicated or lost deliveries")
	}
	st := k.fixture()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, ev := range st.events {
		data := ev["data"].(map[string]any)
		if !strings.HasSuffix(fmtAction(ev), "call.completed") {
			continue
		}
		found := false
		for _, tc := range names {
			if data["source_event"] == tc.name {
				found = true
				if data["direction"] != tc.direction || data["result"] != tc.result {
					t.Fatalf("%s mapping: %#v", tc.name, data)
				}
			}
		}
		if !found {
			t.Fatal("unknown fixture event")
		}
	}
}
func TestBackfill1000RangePagingAndIdempotence(t *testing.T) {
	k := newKit(t)
	// Increase only this synthetic firm's API quota for the deliberate bulk test.
	rate := k.Admin.Do("PATCH", "/api/v1/settings/security.api_rate_per_minute", map[string]any{"value": 20000})
	if rate.Code != http.StatusOK {
		t.Fatalf("bulk fixture API quota: %d", rate.Code)
	}
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)

	k.fake.SetPageSize(137)
	now := time.Now().UTC().Truncate(time.Second)
	from, to := now.Add(-2*time.Hour), now.Add(-time.Minute)
	for i := 0; i < 1000; i++ {
		k.fake.PutVoice(googlefake.VoiceActivity{ID: fmt.Sprintf("backfill-%d", i), Time: now.Add(-time.Hour).Format(time.RFC3339), Actor: "jordan.testwell@example.com", EventName: "call_placed", Source: "+15555550111", Dest: "+15555550123"})
	}
	input := map[string]any{"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339)}
	for _, bad := range []map[string]any{{"from": "bad", "to": to.Format(time.RFC3339)}, {"from": to.Format(time.RFC3339), "to": from.Format(time.RFC3339)}} {
		r := k.directContract("/contracts/phone/backfill", fmt.Sprint(bad), bad, true)
		if !strings.Contains(r.Body.String(), "invalid_input") {
			t.Fatal("invalid backfill accepted")
		}
	}
	out := k.directContract("/contracts/phone/backfill", "backfill-first", input, true)
	mustOK(t, out.Body.String())
	if !strings.Contains(out.Body.String(), `"queued":1000`) {
		t.Fatalf("backfill count: %s", out.Body.String())
	}
	out = k.directContract("/contracts/phone/backfill", "backfill-second", input, true)
	mustOK(t, out.Body.String())
	if !strings.Contains(out.Body.String(), `"queued":0`) {
		t.Fatal("backfill replay enqueued calls")
	}
	gotFrom, gotTo := k.fake.VoiceRange()
	if gotFrom != input["from"] || gotTo != input["to"] {
		t.Fatal("Reports range not forwarded")
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	k.drain()
	if k.eventCount("call.completed") != 1000 {
		t.Fatal("bulk backfill was not delivered through the phone contract")
	}
	st := k.fixture()
	st.mu.Lock()
	for _, ev := range st.events {
		if strings.HasSuffix(fmtAction(ev), "call.completed") {
			data := ev["data"].(map[string]any)
			if data["backfilled"] != true {
				st.mu.Unlock()
				t.Fatal("delivered backfill flag missing")
			}
		}
	}
	st.mu.Unlock()
	var count int
	if err := k.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE action='call.completed' AND payload->>'backfilled'='true' AND sent`).Scan(&count); err != nil || count != 1000 {
		t.Fatalf("backfill flags: %d %v", count, err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	k.drain()
	if k.eventCount("call.completed") != 1000 {
		t.Fatal("repeat bulk worker duplicated events")
	}
}

func TestMeetingPersistenceFailureConflictRetryAndMetadata(t *testing.T) {
	k := newKit(t)
	input := map[string]any{"calendar_event_id": "00000000-0000-4000-8000-000000000001", "topic": "Sample v. Placeholder consult", "start": time.Now().UTC().Format(time.RFC3339), "host_provider_user_id": "g-user-jordan"}
	if _, err := k.db.Exec(`CREATE FUNCTION fail_meeting_save() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic'; END $$; CREATE TRIGGER fail_meeting BEFORE INSERT ON meetings FOR EACH ROW EXECUTE FUNCTION fail_meeting_save()`); err != nil {
		t.Fatal(err)
	}
	failed := k.directContract("/contracts/meetings/create_meeting_link", "meeting-retry", input, true)
	if !strings.Contains(failed.Body.String(), "unavailable") {
		t.Fatal("meeting insert failure not reported")
	}
	if _, err := k.db.Exec(`DROP TRIGGER fail_meeting ON meetings`); err != nil {
		t.Fatal(err)
	}
	result := k.directContract("/contracts/meetings/create_meeting_link", "meeting-retry", input, true)
	mustOK(t, result.Body.String())
	var response struct {
		Result struct {
			MeetingID string `json:"provider_meeting_id"`
		} `json:"result"`
	}
	if json.Unmarshal(result.Body.Bytes(), &response) != nil {
		t.Fatal("invalid response")
	}
	conf := sampleConference("booked-conference")
	conf.MeetingCode = response.Result.MeetingID
	k.fake.PutConference(conf)
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": conf.Name}).Body)
	k.drain()
	st := k.fixture()
	st.mu.Lock()
	defer st.mu.Unlock()
	sawAvery := false
	for _, event := range st.events {
		data := event["data"].(map[string]any)
		if data["host_provider_user_id"] != "g-user-jordan" || data["topic"] != input["topic"] || data["meeting_type"] != "scheduled" {
			t.Fatalf("booked metadata: %#v", data)
		}
		if strings.HasSuffix(fmtAction(event), "meeting.participant") && data["provider_user_id"] == "g-user-avery" {
			sawAvery = true
			if data["join_time"] != conf.Participants[0].JoinTime || data["leave_time"] != conf.Participants[0].LeaveTime {
				t.Fatal("participant times do not match provider")
			}
		}
	}
	if !sawAvery {
		t.Fatal("participant provider_user_id is not the Directory id")
	}
}
func TestWorkerRetentionAndSyncCursor(t *testing.T) {
	k := newKit(t)
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	if _, err := k.db.Exec(`INSERT INTO contract_results(request_id,contract,operation,result_json,created_at) VALUES('old','phone.provider.v1','softphone','{}',now()-interval '8 days'),('recent','phone.provider.v1','softphone','{}',now())`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	var last time.Time
	if err := k.db.QueryRow(`SELECT last_voice_sync_at FROM health_state WHERE id=1`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	from, _ := k.fake.VoiceRange()
	parsed, err := time.Parse(time.RFC3339Nano, from)
	if err != nil || !parsed.Equal(last.Add(-time.Hour)) {
		t.Fatalf("sync cursor not forwarded: %s", from)
	}
	var old, recent int
	if err := k.db.QueryRow(`SELECT count(*) FILTER(WHERE request_id='old'),count(*) FILTER(WHERE request_id='recent') FROM contract_results`).Scan(&old, &recent); err != nil || old != 0 || recent != 1 {
		t.Fatal("retention window failed")
	}
	var beforeFailure time.Time
	if err := k.db.QueryRow(`SELECT last_voice_sync_at FROM health_state WHERE id=1`).Scan(&beforeFailure); err != nil {
		t.Fatal(err)
	}
	k.fake.SetVoiceAvailable(false)
	_ = k.server.Reconcile(context.Background())
	var after time.Time
	if err := k.db.QueryRow(`SELECT last_voice_sync_at FROM health_state WHERE id=1`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Equal(beforeFailure) {
		t.Fatal("failed Reports sync advanced cursor")
	}
}

func TestSetupSubscriptionFormCSRF(t *testing.T) {
	k := newKit(t)
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	token := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	page := k.Admin.Do("GET", phonegoogle.Prefix+"/setup", nil, "X-Togavsu-Context-Token", token)
	if page.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", page.Code, page.Body)
	}
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page.Body)
	if len(match) != 2 || !strings.Contains(page.Body, "Create or renew Meet subscription") {
		t.Fatal("setup form or frame CSRF token missing")
	}
	csrf := html.UnescapeString(match[1])
	if csrf == k.Admin.CSRF {
		t.Fatal("setup exposed the core session CSRF token")
	}
	path := phonegoogle.Prefix + "/setup/subscription?" + url.Values{"context": {token}}.Encode()
	for _, contentType := range []string{"", "text/plain", "multipart/form-data; boundary=synthetic"} {
		denied := k.Admin.Raw("POST", path, []byte("csrf=bad"), "Content-Type", contentType, "X-CSRF-Token", "")
		if denied.Code != http.StatusForbidden {
			t.Fatalf("form bypass with content type %q: %d", contentType, denied.Code)
		}
	}
	for _, bad := range []string{"", "bad", k.Admin.CSRF} {
		denied := k.Admin.Do("POST", path, url.Values{"csrf": {bad}}, "X-CSRF-Token", "")
		if denied.Code != http.StatusForbidden || denied.JSON["code"] != "csrf_required" {
			t.Fatalf("invalid frame CSRF accepted: %d %s", denied.Code, denied.Body)
		}
	}
	result := k.Admin.Do("POST", path, url.Values{"csrf": {csrf}}, "X-CSRF-Token", "")
	if result.Code != http.StatusOK {
		t.Fatalf("form: %d %s", result.Code, result.Body)
	}
	// The form answers with the setup tab as HTML, never with raw JSON or a
	// provider body.
	if result.JSON != nil {
		t.Fatalf("form answered JSON: %s", result.Body)
	}
	if !strings.Contains(result.Body, "Verified") {
		t.Fatalf("form did not report the verified subscription: %s", result.Body)
	}
	// The verification persists across reloads, on the tab and in the JSON call.
	reloaded := k.moduleDo("GET", "/setup", nil)
	if reloaded.Code != http.StatusOK || !strings.Contains(reloaded.Body, "Verified") ||
		!strings.Contains(reloaded.Body, "projects/synthetic/topics/meet") {
		t.Fatalf("reloaded setup: %d %s", reloaded.Code, reloaded.Body)
	}
	api := k.moduleDo("GET", "/api/setup", nil)
	var setup struct {
		Subscription struct {
			Status     string   `json:"status"`
			NextAction string   `json:"next_action"`
			Topic      string   `json:"topic"`
			Targets    []string `json:"targets"`
		} `json:"subscription"`
	}
	if api.Code != http.StatusOK || json.Unmarshal([]byte(api.Body), &setup) != nil ||
		setup.Subscription.Status != "verified" ||
		setup.Subscription.Topic != "projects/synthetic/topics/meet" ||
		len(setup.Subscription.Targets) != 1 ||
		setup.Subscription.NextAction == "" {
		t.Fatalf("api setup parity: %d %s", api.Code, api.Body)
	}
}

func TestFakeRejectsUnissuedBearer(t *testing.T) {
	k := newKit(t)
	client := phonegoogle.GuardedClient(nil)
	for _, path := range []string{"/v2/conferenceRecords/synthetic", "/v2/conferenceRecords/synthetic/participants", "/v2/conferenceRecords/synthetic/transcripts", "/v2/conferenceRecords/synthetic/recordings", "/v2/spaces/synthetic", "/admin/reports/v1/activity/users/all/applications/voice", "/admin/directory/v1/users", "/drive/v3/files/synthetic"} {
		req, err := http.NewRequest("GET", k.fake.URL()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer unissued-synthetic-value")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("unissued bearer accepted: %s", path)
		}
	}
}

func TestPinnedCoreContractLimitRead(t *testing.T) {
	k := newKit(t)
	r := k.ModuleClient(phonegoogle.ID).Do("GET", "/api/v1/settings/modules.contract_call_max_bytes", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("service-safe core limit read: %d", r.Code)
	}
	var out struct {
		Value string `json:"value"`
	}
	if json.Unmarshal([]byte(r.Body), &out) != nil {
		t.Fatal("unreadable core limit response")
	}
	limit, err := strconv.ParseInt(out.Value, 10, 64)
	if err != nil || limit <= 0 {
		t.Fatal("core limit read must return a positive byte limit")
	}
}
