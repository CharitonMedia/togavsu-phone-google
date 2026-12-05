package acceptance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func TestClickToCallOnlyReconcileIsHealthy(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			k := newKit(t)
			k.fake.SetVoiceStatus(status)
			for _, settings := range []struct{ topic, targets string }{
				{"", ""},
				{"projects/synthetic/topics/meet", ""},
				{"projects/synthetic/topics/meet", "[]"},
				{"", `["//meet.googleapis.com/spaces/synthetic"]`},
			} {
				k.setSetting("workspace_events_topic", settings.topic)
				k.setSetting("workspace_events_targets", settings.targets)
				if _, err := k.db.Exec(`INSERT INTO health_state(id,voice_capture_available,last_error,updated_at) VALUES(1,false,'Reconcile failed: voice, subscriptions',now()) ON CONFLICT(id) DO UPDATE SET last_error=EXCLUDED.last_error`); err != nil {
					t.Fatal(err)
				}
				if err := k.server.Reconcile(context.Background()); err != nil {
					t.Fatalf("click-to-call-only cycle: %v", err)
				}
				health := k.moduleDo("GET", "/api/health", nil)
				var state struct {
					Available bool   `json:"voice_capture_available"`
					Message   string `json:"message"`
					LastError string `json:"last_error"`
				}
				if err := json.Unmarshal([]byte(health.Body), &state); err != nil || health.Code != http.StatusOK || state.Available || state.Message != "Voice capture isn't available" || state.LastError != "" {
					t.Fatalf("health: %s (%v)", health.Body, err)
				}
				page := k.Tab(coretest.Admin, "phone-google", "health", "")
				if page.Code != http.StatusOK || !strings.Contains(page.Body, "Voice capture isn't available") || strings.Contains(page.Body, "Last error:") {
					t.Fatalf("health tab: %s", page.Body)
				}
				click := k.moduleDo("GET", "/api/click-to-call?to=%2B15555550123", nil)
				if click.Code != http.StatusOK || !strings.Contains(click.Body, "voice.google.com") {
					t.Fatalf("click-to-call: %s", click.Body)
				}
			}
			if k.fake.SubscriptionCount() != 0 {
				t.Fatal("unconfigured Meet capture attempted a subscription")
			}
		})
	}
}

func TestReconcileClearsRecoveredErrors(t *testing.T) {
	k := newKit(t)
	k.fake.SetVoiceStatus(http.StatusServiceUnavailable)
	if err := k.server.Reconcile(context.Background()); err == nil || err.Error() != "Reconcile failed: voice" {
		t.Fatalf("transient Voice failure: %v", err)
	}
	k.fake.SetVoiceStatus(0)
	// An invalid configured target list remains a real error.
	k.setSetting("workspace_events_topic", "projects/synthetic/topics/meet")
	k.setSetting("workspace_events_targets", "invalid")
	if err := k.server.Reconcile(context.Background()); err == nil || err.Error() != "Reconcile failed: subscriptions" {
		t.Fatalf("invalid settings: %v", err)
	}
	k.setSetting("workspace_events_targets", "[]")
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	var last string
	if err := k.db.QueryRow(`SELECT last_error FROM health_state WHERE id=1`).Scan(&last); err != nil || last != "" {
		t.Fatalf("recovered cycle: %q %v", last, err)
	}
}

func TestLostWorkspaceSubscriptionIsAdoptedAndRenewed(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	var original string
	if err := k.db.QueryRow(`SELECT name FROM workspace_subscription`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	if _, err := k.db.Exec(`DELETE FROM workspace_subscription`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil {
		t.Fatalf("recover duplicate target after losing local row: %v", err)
	}
	var adopted string
	if err := k.db.QueryRow(`SELECT name FROM workspace_subscription WHERE expires_at>now()`).Scan(&adopted); err != nil || adopted != original {
		t.Fatalf("adopted %q, want %q: %v", adopted, original, err)
	}
	if k.fake.SubscriptionCount() != 3 || k.fake.RenewedTargetCount() != 1 {
		t.Fatal("expected original create, rejected duplicate create, and renewal")
	}
	if err := k.server.Reconcile(context.Background()); err != nil || k.fake.SubscriptionCount() != 3 {
		t.Fatalf("adopted subscription was not retained: %v", err)
	}
}

func TestPullDismissesMissingMessageIDBeforeAcknowledging(t *testing.T) {
	k := newKit(t)
	k.configureWorkspace()
	body := []byte(`{"message":{"data":"c3ludGhldGlj"}}`)
	sum := sha256.Sum256(body)
	key := fmt.Sprintf("dismissed:%x", sum)
	k.fake.SetAckObserver(func(ids []string) bool {
		var n int
		err := k.db.QueryRow(`SELECT count(*) FROM workspace_pushes WHERE message_id=$1 AND dismissed AND NOT processed AND body=$2::jsonb`, key, body).Scan(&n)
		return err == nil && n == 1
	})
	for _, ack := range []string{"ack-missing", "ack-redelivery"} {
		k.fake.QueueNotice(ack, body)
		if err := k.server.Reconcile(context.Background()); err != nil {
			t.Fatalf("missing messageId: %v", err)
		}
	}
	var count int
	if err := k.db.QueryRow(`SELECT count(*) FROM workspace_pushes`).Scan(&count); err != nil || count != 1 || k.fake.AckCount() != 2 {
		t.Fatalf("dismissed receipt dedupe: count=%d acks=%d err=%v", count, k.fake.AckCount(), err)
	}
	if k.fake.ConferenceCount() != 0 {
		t.Fatal("dismissed message was ingested")
	}
	// A failed dismissed-receipt write must leave the message unacknowledged.
	if _, err := k.db.Exec(`CREATE FUNCTION reject_dismissed() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.dismissed THEN RAISE EXCEPTION 'synthetic'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_dismissed BEFORE INSERT ON workspace_pushes FOR EACH ROW EXECUTE FUNCTION reject_dismissed()`); err != nil {
		t.Fatal(err)
	}
	k.fake.QueueNotice("ack-storage", []byte(`{"message":{"data":"YW5vdGhlciBzeW50aGV0aWM="}}`))
	if err := k.server.Reconcile(context.Background()); err == nil || k.fake.AckCount() != 2 {
		t.Fatal("failed dismissed receipt was acknowledged or failure was hidden")
	}
	if _, err := k.db.Exec(`DROP TRIGGER reject_dismissed ON workspace_pushes`); err != nil {
		t.Fatal(err)
	}
	if err := k.server.Reconcile(context.Background()); err != nil || k.fake.AckCount() != 3 {
		t.Fatalf("dismissed receipt did not recover after storage failure: %v", err)
	}
}
