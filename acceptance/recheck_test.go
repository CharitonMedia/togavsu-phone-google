package acceptance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
)

func (k *kit) configureWorkspace() {
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/synthetic"]`)
	k.setSetting("workspace_events_pull_subscription", "projects/synthetic/subscriptions/meet")
}
func noticeBody(id, conference string) []byte {
	inner, _ := json.Marshal(map[string]any{"conferenceRecord": map[string]string{"name": "conferenceRecords/" + conference}})
	raw, _ := json.Marshal(map[string]any{"message": map[string]any{"messageId": id, "data": base64.StdEncoding.EncodeToString(inner), "attributes": map[string]string{"ce-type": "google.workspace.meet.conference.v2.ended"}}})
	return raw
}
func TestCoreHookForwardsAuthorizationAndStoresOnce(t *testing.T) {
	k := newKit(t)
	k.setSetting("workspace_events_audience", "https://example.com/hooks/phone-google/workspace-events")
	k.setSetting("workspace_events_service_account_email", "pubsub@example.com")
	conf := sampleConference("through-core")
	k.fake.PutConference(conf)
	jwt := k.fake.PushJWT("https://example.com/hooks/phone-google/workspace-events", "pubsub@example.com")
	var body any
	if err := json.Unmarshal(noticeBody("through-core", conf.Name), &body); err != nil {
		t.Fatal(err)
	}
	push := func(bearer string) {
		r := k.NewClient().Do("POST", "/hooks/phone-google/workspace-events", body, "Authorization", bearer)
		if r.Code != http.StatusOK || !strings.Contains(r.Body, `"stored":true`) {
			t.Fatalf("core hook: %d %s", r.Code, r.Body)
		}
	}
	for _, bad := range []string{"", "Bearer " + jwt + "bad", "Bearer " + k.fake.PushJWT("wrong", "pubsub@example.com")} {
		r := k.NewClient().Do("POST", "/hooks/phone-google/workspace-events", body, "Authorization", bad)
		if r.Code != http.StatusUnauthorized {
			t.Fatalf("bad identity accepted: %d", r.Code)
		}
	}
	push("Bearer " + jwt)
	calls := k.fake.ConferenceCount()
	push("Bearer " + jwt)
	var n int
	if err := k.db.QueryRow(`SELECT count(*) FROM workspace_pushes WHERE message_id='through-core' AND NOT dismissed AND processed`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("verified receipt: count=%d error=%v", n, err)
	}
	if k.fake.ConferenceCount() != calls || k.fake.CertCount() != 1 {
		t.Fatal("redelivery fetched the conference again or identity was not verified")
	}
	k.drain()
	if k.eventCount("meeting.ended") != 1 || k.eventCount("meeting.participant") != 2 {
		t.Fatal("hook did not emit meeting events once")
	}
}

func TestPullPersistsBeforeAckRetriesIngestAndDeduplicates(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	conf := sampleConference("pull-conference")
	k.fake.PutConference(conf)
	k.fake.QueueNotice("ack-one", noticeBody("message-one", conf.Name))
	k.fake.SetAckObserver(func(ids []string) bool {
		var n int
		err := k.db.QueryRow(`SELECT count(*) FROM workspace_pushes WHERE message_id='message-one' AND NOT dismissed`).Scan(&n)
		return err == nil && n == 1
	})
	k.fake.SetConferenceFailure(true)
	if err := k.server.Reconcile(context.Background()); err == nil {
		t.Fatal("failed ingest not reported")
	}
	if k.fake.AckCount() != 1 {
		t.Fatal("stored receipt not acknowledged")
	}
	var processed bool
	if err := k.db.QueryRow(`SELECT processed FROM workspace_pushes WHERE message_id='message-one'`).Scan(&processed); err != nil || processed {
		t.Fatalf("failed ingest lost: %v", err)
	}
	k.fake.SetConferenceFailure(false)
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	k.drain()
	if k.eventCount("meeting.ended") != 1 {
		t.Fatal("stored ingest not retried")
	}
	before := k.fake.ConferenceCount()
	k.fake.QueueNotice("ack-redelivery", noticeBody("message-one", conf.Name))
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k.fake.ConferenceCount() != before || k.fake.AckCount() != 2 {
		t.Fatal("redelivered message was refetched or not acked")
	}
	// Storage failure must leave the message on Pub/Sub for redelivery.
	k.fake.SetAckObserver(nil)
	if _, err := k.db.Exec(`CREATE FUNCTION reject_push() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.message_id='message-storage' THEN RAISE EXCEPTION 'synthetic'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_push BEFORE INSERT ON workspace_pushes FOR EACH ROW EXECUTE FUNCTION reject_push()`); err != nil {
		t.Fatal(err)
	}
	k.fake.QueueNotice("ack-storage", noticeBody("message-storage", conf.Name))
	k.fake.QueueNotice("ack-stored", noticeBody("message-stored", conf.Name))
	_ = k.server.Reconcile(context.Background())
	if k.fake.AckCount() != 3 {
		t.Fatal("mixed batch must acknowledge only its stored message")
	}
	if _, err := k.db.Exec(`DROP TRIGGER reject_push ON workspace_pushes`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k.fake.AckCount() != 4 {
		t.Fatal("failed store not redelivered")
	}
}
func TestOutboxPoisonDoesNotBlockGoodEvent(t *testing.T) {
	for _, status := range []int{400, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			k := newKit(t)
			k.configureWorkspace()
			k.poisonStatus.Store(int64(status))
			_, err := k.db.Exec(`INSERT INTO event_outbox(event_key,contract,action,payload,created_at) VALUES('a-poison','phone.provider.v1','call.completed','{"provider":"phone-google","source_event":"poison"}',now()-interval '1 second'),('b-good','phone.provider.v1','call.completed','{"provider":"phone-google","source_event":"good"}',now())`)
			if err != nil {
				t.Fatal(err)
			}
			if err = k.server.Reconcile(context.Background()); err == nil {
				t.Fatal("poison not reported")
			}
			var failed, sent bool
			var attempts int
			var last string
			if err = k.db.QueryRow(`SELECT failed,attempts,last_error FROM event_outbox WHERE event_key='a-poison'`).Scan(&failed, &attempts, &last); err != nil {
				t.Fatal(err)
			}
			if failed != (status == 400) || attempts != 1 || last == "" {
				t.Fatalf("failure state: %v %d %q", failed, attempts, last)
			}
			if err = k.db.QueryRow(`SELECT sent FROM event_outbox WHERE event_key='b-good'`).Scan(&sent); err != nil || !sent {
				t.Fatal("good event blocked")
			}
			_ = k.server.Reconcile(context.Background())
			want := int64(2)
			if status == 400 {
				want = 1
			}
			if k.poisonCalls.Load() != want {
				t.Fatal("wrong permanent/transient retry behavior")
			}
			health := k.moduleDo("GET", "/api/health", nil)
			if status == 400 && !strings.Contains(health.Body, `"failed_events":1`) {
				t.Fatal("failed event count missing")
			}
			if strings.Contains(k.logs.String(), "secret body") || strings.Contains(last, "secret body") {
				t.Fatal("upstream text leaked")
			}
		})
	}
}
func TestStartedTranscriptWaitsForGeneratedFileAndKeepsSpeakers(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	conf := sampleConference("transcript-states")
	conf.TranscriptState = "STARTED"
	k.fake.PutConference(conf)
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": conf.Name}).Body)
	k.drain()
	if k.fake.EntryCount() != 0 {
		t.Fatal("STARTED transcript entries fetched")
	}
	st := k.fixture()
	st.mu.Lock()
	for _, ev := range st.events {
		if strings.HasSuffix(fmtAction(ev), "meeting.recording.ready") && ev["data"].(map[string]any)["transcript_ref"] != nil {
			t.Fatal("partial transcript advertised")
		}
	}
	if len(st.filed) != 0 {
		t.Fatal("partial transcript filed")
	}
	st.mu.Unlock()
	conf.TranscriptState = "FILE_GENERATED"
	k.fake.PutConference(conf)
	jwt := k.fake.PushJWT("https://example.com/hooks/phone-google/workspace-events", "pubsub@example.com")
	k.setSetting("workspace_events_audience", "https://example.com/hooks/phone-google/workspace-events")
	k.setSetting("workspace_events_service_account_email", "pubsub@example.com")
	if r := k.push("generated", conf.Name, "google.workspace.meet.transcript.v2.fileGenerated", jwt); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	k.drain()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.filed) != 1 || st.filed[0] != conf.Transcript+"\n" {
		t.Fatalf("completed transcript speakers: %#v", st.filed)
	}
	if k.eventCountLocked(st, "meeting.recording.ready") != 2 {
		t.Fatal("completed artifact did not enrich prior notice")
	}
}
func (k *kit) eventCountLocked(st *fixtureState, action string) int {
	n := 0
	for _, ev := range st.events {
		if strings.HasSuffix(fmtAction(ev), action) {
			n++
		}
	}
	return n
}
func TestVoiceLookbackAndSkippedUnknowns(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	k.setSetting("voice_sync_lookback_seconds", "3600")
	mustOK(t, k.moduleDo("POST", "/api/voice/sync", nil).Body)
	at := time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)
	for _, name := range []string{"call_placed", "unknown", "Call Placed", "call_internal"} {
		k.fake.PutVoice(googlefake.VoiceActivity{ID: name, Time: at, Actor: "jordan.testwell@example.com", EventName: name})
	}
	mustOK(t, k.moduleDo("POST", "/api/voice/sync", nil).Body)
	k.drain()
	if k.eventCount("call.completed") != 1 {
		t.Fatal("late call lost or unknown became a call")
	}
	var skipped int
	if err := k.db.QueryRow(`SELECT count(*) FROM voice_imports WHERE skipped`).Scan(&skipped); err != nil || skipped != 3 {
		t.Fatalf("skipped imports: %d %v", skipped, err)
	}
	h := k.moduleDo("GET", "/api/health", nil)
	if !strings.Contains(h.Body, `"skipped_voice_imports":3`) {
		t.Fatal("skipped count missing")
	}
}
func TestMultipleWorkspaceTargetsCreateAndRenew(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	k.setSetting("workspace_events_targets", `["//meet.googleapis.com/spaces/first","//meet.googleapis.com/spaces/second"]`)
	mustOK(t, k.moduleDo("POST", "/api/subscription", nil).Body)
	var n int
	if err := k.db.QueryRow(`SELECT count(DISTINCT target) FROM workspace_subscription`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("targets: %d %v", n, err)
	}
	if k.fake.SubscriptionCount() != 2 {
		t.Fatal("missing create")
	}
	if _, err := k.db.Exec(`UPDATE workspace_subscription SET expires_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k.fake.SubscriptionCount() != 4 || k.fake.RenewedTargetCount() != 2 {
		t.Fatal("both targets must renew")
	}
}
func TestWorkerSurvivesTransientSettingsFailure(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	k.setSetting("voice_sync_interval_seconds", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); k.server.Run(ctx) }()
	// Observe progress without setting a deadline on worker completion.
	for {
		var n int
		_ = k.db.QueryRow(`SELECT count(*) FROM health_state WHERE last_voice_sync_at IS NOT NULL`).Scan(&n)
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	k.refuseSettings.Store(true)
	for {
		var last string
		_ = k.db.QueryRow(`SELECT last_error FROM health_state WHERE id=1`).Scan(&last)
		if strings.Contains(last, "interval") {
			break
		}
		select {
		case <-done:
			t.Fatal("worker exited on failed settings")
		default:
		}
		time.Sleep(time.Millisecond)
	}
	k.refuseSettings.Store(false)
	k.fake.PutVoice(googlefake.VoiceActivity{ID: "after-settings", Time: time.Now().UTC().Format(time.RFC3339), Actor: "jordan.testwell@example.com", EventName: "call_placed"})
	for {
		var n int
		_ = k.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE sent`).Scan(&n)
		if n > 0 {
			break
		}
		select {
		case <-done:
			t.Fatal("worker exited")
		default:
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if !strings.Contains(k.logs.String(), "interval") || !strings.Contains(k.logs.String(), "voice") {
		t.Fatal("failing step names not logged")
	}
}
func TestDismissedPushRetentionAndCertificateCache(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	k.setSetting("dismissed_push_retention_days", "7")
	k.setSetting("workspace_events_audience", "https://example.com/hooks/phone-google/workspace-events")
	k.setSetting("workspace_events_service_account_email", "pubsub@example.com")
	jwt := k.fake.PushJWT("https://example.com/hooks/phone-google/workspace-events", "pubsub@example.com")
	k.fake.PutConference(sampleConference("certs"))
	for _, id := range []string{"first", "second"} {
		if k.push(id, "certs", "google.workspace.meet.conference.v2.ended", jwt).Code != 200 {
			t.Fatal("valid JWT rejected")
		}
	}
	if k.fake.CertCount() != 1 {
		t.Fatal("certificates not cached")
	}
	k.offset.Add(61)
	if k.push("after-cache", "certs", "google.workspace.meet.conference.v2.ended", jwt).Code != 200 || k.fake.CertCount() != 2 {
		t.Fatal("expired certificates not refreshed")
	}
	_, err := k.db.Exec(`INSERT INTO workspace_pushes(message_id,body,dismissed,received_at) VALUES('old-dismissed','{}',true,now()-interval '8 days'),('recent-dismissed','{}',true,now())`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = k.db.Exec(`INSERT INTO workspace_pushes(message_id,body,dismissed,received_at) VALUES('old-retry',$1,false,now()-interval '8 days')`, noticeBody("old-retry", "certs")); err != nil {
		t.Fatal(err)
	}
	k.fake.SetConferenceFailure(true)
	if err = k.server.Reconcile(context.Background()); err == nil {
		t.Fatal("failed stored import should report its step")
	}
	var old, recent, retry int
	if err = k.db.QueryRow(`SELECT count(*) FILTER(WHERE message_id='old-dismissed'),count(*) FILTER(WHERE message_id='recent-dismissed'),count(*) FILTER(WHERE message_id='old-retry') FROM workspace_pushes`).Scan(&old, &recent, &retry); err != nil || old != 0 || recent != 1 || retry != 1 {
		t.Fatalf("retention: %d %d %d %v", old, recent, retry, err)
	}
}

func TestGoogleAuthSettingsInvalidateCachedToken(t *testing.T) {
	k := newKit(t)
	call := func(id string) string {
		return k.directContract("/contracts/phone/staff_mapping", id, map[string]any{}, true).Body.String()
	}
	mustOK(t, call("cached-oauth"))
	// Removing any active OAuth key must refuse a cached token immediately.
	for _, key := range []string{"oauth_client_id", "oauth_client_secret", "oauth_refresh_token"} {
		value := k.fake.OAuthSettings()[key]
		k.setSetting(key, "")
		if !strings.Contains(call("missing-"+key), "unavailable") {
			t.Fatalf("cached token ignored %s change", key)
		}
		k.setSetting(key, value)
	}
	k.setSetting("service_account_json", k.fake.ServiceAccountJSON())
	k.setSetting("impersonate_user", "jordan.testwell@example.com")
	k.setSetting("auth_mode", "service_account")
	mustOK(t, call("changed-mode"))
	tokens, _ := k.fake.Counts()
	if tokens != 2 {
		t.Fatal("auth mode change did not refresh")
	}
	k.setSetting("impersonate_user", "")
	if !strings.Contains(call("missing-user"), "unavailable") {
		t.Fatal("cached token ignored impersonation change")
	}
	k.setSetting("impersonate_user", "jordan.testwell@example.com")
	k.setSetting("service_account_json", "")
	if !strings.Contains(call("missing-sa-key"), "unavailable") {
		t.Fatal("cached token ignored service key change")
	}
	k.setSetting("service_account_json", k.fake.ServiceAccountJSON())
	mustOK(t, call("restored-sa"))
}

func TestCommittedMeetIsNotRefetchedAfterBrokerFailure(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	conf := sampleConference("committed-meet")
	k.fake.PutConference(conf)
	k.fake.QueueNotice("ack-committed", noticeBody("committed", conf.Name))
	k.failPush.Store(true)
	if err := k.server.Reconcile(context.Background()); err == nil {
		t.Fatal("broker failure not reported")
	}
	var processed bool
	if err := k.db.QueryRow(`SELECT processed FROM workspace_pushes WHERE message_id='committed'`).Scan(&processed); err != nil || !processed {
		t.Fatalf("committed ingest left notice retrying: %v", err)
	}
	calls := k.fake.ConferenceCount()
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k.fake.ConferenceCount() != calls {
		t.Fatal("outbox failure caused conference refetch")
	}
	k.drain()
	if k.eventCount("meeting.ended") != 1 {
		t.Fatal("failed broker event not recovered")
	}
}
