package phonegoogle

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

const subscriptionTTL = "86400s"
const renewLeadSeconds = sixty * sixty

var errSubscriptionIncomplete = errors.New("Meet subscription settings are incomplete")

var meetEventTypes = []string{"google.workspace.meet.conference.v2.started", "google.workspace.meet.conference.v2.ended", "google.workspace.meet.transcript.v2.fileGenerated", "google.workspace.meet.recording.v2.fileGenerated"}

func (s *Server) setupSubscription(ctx context.Context, force bool) error {
	_, _, err := s.setupSubscriptionChecked(ctx, force)
	return err
}

func (s *Server) setupSubscriptionChecked(ctx context.Context, force bool) (string, string, error) {
	s.subscriptionMu.Lock()
	defer s.subscriptionMu.Unlock()
	values, _ := s.settings(ctx)
	topic := strings.TrimSpace(values[topicSetting])
	rawTargets := strings.TrimSpace(values[targetsSetting])
	issues, targets, incomplete := checkSubscriptionSettings(topic, rawTargets)
	if len(issues) > zero {
		if force {
			return topic, rawTargets, &subscriptionValidationError{incomplete: incomplete, issues: issues}
		}
		if incomplete {
			// Unconfigured capture stays quiet until the firm configures it.
			return topic, rawTargets, nil
		}
		return topic, rawTargets, fmt.Errorf("Meet subscription settings are invalid")
	}
	var firstErr error
	for _, target := range targets {
		if err := s.setupTarget(ctx, topic, strings.TrimSpace(target), force); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return topic, rawTargets, firstErr
}
func (s *Server) setupTarget(ctx context.Context, topic, target string, force bool) error {
	var name string
	var expiry time.Time
	err := s.c.DB.QueryRowContext(ctx, `SELECT name,expires_at FROM workspace_subscription WHERE target=$1`, target).Scan(&name, &expiry)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !force && name != "" && s.now().Add(secondsDuration(renewLeadSeconds)).Before(expiry) {
		return nil
	}
	g, err := s.google(ctx)
	if err != nil {
		return err
	}
	method, path := http.MethodPost, "/v1/subscriptions"
	in := map[string]any{"targetResource": target, "eventTypes": meetEventTypes, "notificationEndpoint": map[string]string{"pubsubTopic": topic}, "ttl": subscriptionTTL}
	if name != "" {
		method = http.MethodPatch
		path = "/v1/" + name + "?updateMask=ttl"
		in = map[string]any{"ttl": subscriptionTTL}
	}
	var op struct {
		Name     string          `json:"name"`
		Done     bool            `json:"done"`
		Error    json.RawMessage `json:"error"`
		Response struct {
			Name       string `json:"name"`
			ExpireTime string `json:"expireTime"`
		} `json:"response"`
	}
	if err = g.do(ctx, method, path, in, &op); err != nil {
		if method != http.MethodPost || googleStatus(err) != http.StatusConflict {
			return err
		}
		// A lost local receipt must not strand a still-active remote subscription.
		name, err = g.findSubscription(ctx, target)
		if err != nil {
			return err
		}
		if err = g.do(ctx, http.MethodPatch, "/v1/"+name+"?updateMask=ttl", map[string]any{"ttl": subscriptionTTL}, &op); err != nil {
			return err
		}
	}
	// Workspace Events returns a long-running operation; pending operations are retried by the worker.
	for !op.Done {
		if op.Name == "" {
			return fmt.Errorf("Workspace subscription response is incomplete")
		}
		timer := time.NewTimer(secondsDuration(one))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if err = g.do(ctx, http.MethodGet, "/v1/"+op.Name, nil, &op); err != nil {
			return err
		}
	}
	if len(op.Error) > zero {
		return fmt.Errorf("Workspace subscription failed")
	}
	expiry, err = time.Parse(time.RFC3339, op.Response.ExpireTime)
	if err != nil || op.Response.Name == "" {
		return fmt.Errorf("Workspace subscription response is incomplete")
	}
	_, err = s.c.DB.ExecContext(ctx, `INSERT INTO workspace_subscription(target,name,expires_at) VALUES($1,$2,$3) ON CONFLICT(target) DO UPDATE SET name=EXCLUDED.name,expires_at=EXCLUDED.expires_at`, target, op.Response.Name, expiry)
	return err
}

func (g *googleClient) findSubscription(ctx context.Context, target string) (string, error) {
	var events []string
	for _, event := range meetEventTypes {
		events = append(events, "event_types:"+strconv.Quote(event))
	}
	query := url.Values{"filter": {"(" + strings.Join(events, " OR ") + ") AND target_resource=" + strconv.Quote(target)}}
	for {
		var list struct {
			Subscriptions []struct {
				Name       string   `json:"name"`
				Target     string   `json:"targetResource"`
				EventTypes []string `json:"eventTypes"`
			} `json:"subscriptions"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := g.do(ctx, http.MethodGet, "/v1/subscriptions?"+query.Encode(), nil, &list); err != nil {
			return "", err
		}
		for _, subscription := range list.Subscriptions {
			if subscription.Name == "" || subscription.Target != target {
				continue
			}
			complete := true
			for _, event := range meetEventTypes {
				if !slices.Contains(subscription.EventTypes, event) {
					complete = false
					break
				}
			}
			if complete {
				return subscription.Name, nil
			}
		}
		if list.NextPageToken == "" {
			return "", fmt.Errorf("Existing Workspace subscription could not be found")
		}
		query.Set("pageToken", list.NextPageToken)
	}
}

// runSubscription is the shared verification path of the setup form and the JSON
// call: it runs the subscription setup and persists the result for the setup tab,
// the health tab and GET /api/setup.
func (s *Server) runSubscription(ctx context.Context) error {
	topic, rawTargets, err := s.setupSubscriptionChecked(ctx, true)
	s.saveSubscriptionState(ctx, topic, rawTargets, err)
	return err
}

func (s *Server) apiSubscription(w http.ResponseWriter, r *http.Request) {
	err := s.runSubscription(r.Context())
	if err != nil {
		var v *subscriptionValidationError
		if errors.As(err, &v) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "Workspace subscription could not be configured"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Run performs the one-time resend of lost events, then capture, stored-push retries, outbox retries, renewal and retention until cancellation.
func (s *Server) Run(ctx context.Context) {
	interval := manifestInterval()
	resent := false
	for {
		if ctx.Err() != nil {
			return
		}
		// The one-time resend runs before the outbox is flushed, and is tried again each
		// cycle until the database has recorded it.
		if !resent {
			if _, err := s.ResendLostEvents(ctx); err != nil {
				s.c.Log.Printf("Resend of lost events failed")
			} else {
				resent = true
			}
		}
		value, err := strconv.Atoi(s.setting(ctx, "voice_sync_interval_seconds"))
		validInterval := err == nil && value >= one
		if validInterval {
			interval = value
		}
		_ = s.Reconcile(ctx) // Reconcile records each failing step with safe local text.
		if !validInterval {
			s.recordStepError(ctx, "interval")
		}
		timer := time.NewTimer(secondsDuration(interval))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// The fallback comes from the same embedded manifest installed by the core.
func manifestInterval() int {
	raw, err := packageFS.ReadFile("package/togavsu-module.yaml")
	if err != nil {
		panic("embedded manifest is missing")
	}
	manifest, err := modulekit.ParseManifest(raw)
	if err != nil {
		panic("embedded manifest is invalid")
	}
	for _, setting := range manifest.Settings {
		if setting.Key == "voice_sync_interval_seconds" {
			n, err := strconv.Atoi(setting.Default)
			if err == nil && n >= one {
				return n
			}
		}
	}
	panic("embedded sync interval is invalid")
}

// Reconcile executes independent durable queues even when another step fails.
func (s *Server) Reconcile(ctx context.Context) error {
	steps := []struct {
		name string
		run  func() error
	}{
		{"voice", func() error { _, err := s.importVoice(ctx, false); return err }},
		{"pubsub_pull", func() error { return s.pullWorkspacePushes(ctx) }},
		{"stored_pushes", func() error { return s.retryWorkspacePushes(ctx) }},
		{"outbox", func() error { return s.flushOutbox(ctx) }},
		{"subscriptions", func() error { return s.setupSubscription(ctx, false) }},
		{"contract_retention", func() error {
			_, err := s.c.DB.ExecContext(ctx, `DELETE FROM contract_results WHERE created_at<$1`, s.now().AddDate(zero, zero, -contractIdempotencyDays))
			return err
		}},
		{"dismissed_push_retention", func() error {
			days, err := strconv.Atoi(s.setting(ctx, "dismissed_push_retention_days"))
			if err != nil || days < one {
				return fmt.Errorf("Push retention setting is invalid")
			}
			_, err = s.c.DB.ExecContext(ctx, `DELETE FROM workspace_pushes WHERE dismissed AND received_at<$1`, s.now().AddDate(zero, zero, -days))
			return err
		}},
	}
	var failures []string
	for _, step := range steps {
		if step.run() != nil {
			s.c.Log.Printf("Reconcile step %s failed", step.name)
			failures = append(failures, step.name)
		}
	}
	if len(failures) > zero {
		message := "Reconcile failed: " + strings.Join(failures, ", ")
		_ = s.updateLastError(ctx, message)
		return fmt.Errorf("%s", message)
	}
	return s.updateLastError(ctx, "")
}
func (s *Server) updateLastError(ctx context.Context, message string) error {
	if err := s.ensureHealth(ctx); err != nil {
		return err
	}
	_, err := s.c.DB.ExecContext(ctx, `UPDATE health_state SET last_error=$1,updated_at=$2 WHERE id=$3`, message, s.now(), one)
	return err
}
func (s *Server) recordStepError(ctx context.Context, step string) {
	message := "Reconcile step " + step + " failed"
	s.c.Log.Print(message)
	_ = s.updateLastError(ctx, message)
}
