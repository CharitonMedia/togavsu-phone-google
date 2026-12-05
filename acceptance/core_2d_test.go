package acceptance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func TestRecordingLimitThroughRealCore(t *testing.T) {
	k := newKit(t)
	conf := sampleConference("recording-limit")
	conf.Recording = bytes.Repeat([]byte("x"), 1024)
	k.fake.PutConference(conf)
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": conf.Name}).Body)
	var ref string
	if err := k.db.QueryRow(`SELECT ref FROM artifacts WHERE drive_file_id IS NOT NULL`).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/settings/modules.contract_call_max_bytes", map[string]any{"value": 1024})
	out := k.consumerCall("meetings.provider.v1", "artifact", map[string]any{"ref": ref})
	if out["ok"] != false || out["error"].(map[string]any)["code"] != "too_large" {
		t.Fatalf("oversized contract result: %#v", out)
	}
	metadata, media := k.fake.DriveCounts()
	if metadata != 1 || media != 0 {
		t.Fatalf("oversized recording fetched: metadata=%d media=%d", metadata, media)
	}
	k.failLimitRead.Store(true)
	out = k.consumerCall("meetings.provider.v1", "artifact", map[string]any{"ref": ref})
	if out["ok"] != false || out["error"].(map[string]any)["code"] != "unavailable" {
		t.Fatalf("failed limit read: %#v", out)
	}
	_, media = k.fake.DriveCounts()
	if media != 0 {
		t.Fatal("failed limit read downloaded recording")
	}
	k.failLimitRead.Store(false)
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/settings/modules.contract_call_max_bytes", map[string]any{"value": 4096})
	out = k.consumerCall("meetings.provider.v1", "artifact", map[string]any{"ref": ref})
	if out["ok"] != true {
		t.Fatalf("recovered limit read: %#v", out)
	}
	_, media = k.fake.DriveCounts()
	if media != 1 {
		t.Fatal("permitted recording was not downloaded once")
	}
}

func TestSubscriptionRequiresConfiguredTopicAndTargets(t *testing.T) {
	k := newKit(t)
	for _, settings := range []struct{ topic, targets string }{
		{"", ""},
		{"projects/synthetic/topics/meet", ""},
		{"projects/synthetic/topics/meet", "[]"},
		{"", `["//meet.googleapis.com/spaces/synthetic"]`},
		{"   ", `["//meet.googleapis.com/spaces/synthetic"]`},
		{"projects/synthetic/topics/meet", "   "},
	} {
		k.setSetting("workspace_events_topic", settings.topic)
		k.setSetting("workspace_events_targets", settings.targets)
		r := k.moduleDo("POST", "/api/subscription", nil)
		var out struct{ Code, Message string }
		if json.Unmarshal([]byte(r.Body), &out) != nil || r.Code != http.StatusUnprocessableEntity || out.Code != "validation_failed" || out.Message != "Meet subscription settings are incomplete" {
			t.Fatalf("incomplete subscription: %d %s", r.Code, r.Body)
		}
		if err := k.server.Reconcile(context.Background()); err != nil {
			t.Fatalf("unconfigured worker: %v", err)
		}
	}
	if k.fake.SubscriptionCount() != 0 {
		t.Fatal("incomplete settings created subscription")
	}
}

func TestTimestampedWebhookHeaders(t *testing.T) {
	k := newKit(t)
	for _, endpoint := range []string{"/events", "/contracts/phone/staff_mapping"} {
		body := []byte(`{"id":"timestamp-event","action":"synthetic"}`)
		if endpoint != "/events" {
			body = []byte(`{"request_id":"timestamp-contract","input":{}}`)
		}
		for _, mode := range []string{"mismatch", "expired", "future", "valid"} {
			at := time.Now()
			if mode == "expired" {
				at = at.Add(-6 * time.Minute)
			}
			if mode == "future" {
				at = at.Add(6 * time.Minute)
			}
			req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
			req.Header = modulekit.SignWebhookHeaders(k.secret, at, body)
			if mode == "mismatch" {
				req.Header.Set("X-Togavsu-Timestamp", strconv.FormatInt(at.Unix()+1, 10))
			}
			r := httptest.NewRecorder()
			k.handler.ServeHTTP(r, req)
			if mode == "valid" {
				if r.Code != http.StatusOK {
					t.Fatalf("valid signature: %d", r.Code)
				}
				if endpoint != "/events" {
					mustOK(t, r.Body.String())
				}
			} else if endpoint == "/events" {
				if r.Code != http.StatusUnauthorized {
					t.Fatalf("%s event signature accepted", mode)
				}
			} else {
				var out struct{ Error struct{ Code string } }
				if json.Unmarshal(r.Body.Bytes(), &out) != nil || out.Error.Code != "not_allowed" {
					t.Fatalf("%s contract signature accepted", mode)
				}
			}
		}
	}
}

func TestContractEventsPreserveEnvelopeAndDeduplicateRetry(t *testing.T) {
	k := newKit(t)
	conf := sampleConference("event-envelope")
	k.fake.PutConference(conf)
	mustOK(t, k.moduleDo("POST", "/api/meetings/ingest", map[string]any{"conference_id": conf.Name}).Body)
	k.drain()
	st := k.fixture()
	st.mu.Lock()
	originalCount := len(st.events)
	for _, event := range st.events {
		id, _ := event["event_id"].(string)
		occurred, _ := event["occurred_at"].(string)
		var storedID, storedTime string
		if err := k.db.QueryRow(`SELECT event_id::text,to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM event_outbox WHERE event_id=$1`, id).Scan(&storedID, &storedTime); err != nil {
			st.mu.Unlock()
			t.Fatal(err)
		}
		if id != storedID || occurred != storedTime || len(id) != 36 || event["contract"] != "meetings.provider.v1" || event["data"].(map[string]any)["provider"] != "phone-google" {
			st.mu.Unlock()
			t.Fatal("contract event envelope did not preserve its durable identity, time and payload")
		}
	}
	st.mu.Unlock()
	if originalCount == 0 {
		t.Fatal("no contract events delivered")
	}
	// Model a lost broker response after it committed the event, then retry the outbox.
	if _, err := k.db.Exec(`UPDATE event_outbox SET sent=false`); err != nil {
		t.Fatal(err)
	}
	k.drain()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.events) != originalCount {
		t.Fatal("broker retry duplicated delivered contract events")
	}
}
