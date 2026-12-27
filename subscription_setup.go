package phonegoogle

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Verification states of the Meet subscription settings. The setup tab shows them in
// its own words, GET /api/setup returns the same state, and the health tab names it
// apart from the Voice capture state.
const (
	subscriptionUnverified  = "unverified"
	subscriptionVerified    = "verified"
	subscriptionIncomplete  = "incomplete"
	subscriptionInvalid     = "invalid"
	subscriptionUnavailable = "unavailable"
)

// The setting keys the subscription verification reads.
const (
	topicSetting   = "workspace_events_topic"
	targetsSetting = "workspace_events_targets"
)

// The setup steps a missing or malformed setting needs. They name the core's settings
// for this module, never a provider body.
const (
	topicStep   = "In the core's settings for this module, set workspace_events_topic to the firm's Pub/Sub topic, in the form projects/PROJECT/topics/TOPIC."
	targetsStep = "In the core's settings for this module, set workspace_events_targets to a JSON list of target resources, such as [\"//meet.googleapis.com/spaces/SPACE-ID\"]. Each target is a Meet space or a Cloud Identity user."
)

// topicPattern is the Pub/Sub topic form the Workspace Events API accepts.
var topicPattern = regexp.MustCompile(`^projects/[^/]+/topics/[^/]+$`)

// subscriptionIssue is one field-level problem with the subscription settings, and
// the setup step that fixes it. Never a secret or a provider response.
type subscriptionIssue struct {
	Field   string `json:"field"`
	Message string `json:"message"`
	Step    string `json:"step"`
}

// subscriptionState is the setup tab's Meet subscription verification: the persisted
// result of the last verification, paired with the live settings it covered. GET
// /api/setup returns the same fields the setup tab shows.
type subscriptionState struct {
	Status     string              `json:"status"`
	Issues     []subscriptionIssue `json:"issues"`
	NextAction string              `json:"next_action"`
	Ref        string              `json:"ref,omitempty"`
	CheckedAt  *time.Time          `json:"checked_at"`
	Topic      string              `json:"topic"`
	Targets    []string            `json:"targets"`
}

// StatusLabel is the status in the setup tab's words.
func (s subscriptionState) StatusLabel() string {
	switch s.Status {
	case subscriptionVerified:
		return "Verified"
	case subscriptionIncomplete:
		return "Needs setup"
	case subscriptionInvalid:
		return "Needs a fix"
	case subscriptionUnavailable:
		return "Google could not be reached"
	default:
		return "Not verified yet"
	}
}

// CheckedAtLabel is when the last verification ran, in the tab's words.
func (s subscriptionState) CheckedAtLabel() string {
	if s.CheckedAt == nil {
		return "never"
	}
	return s.CheckedAt.Format(time.RFC3339)
}

// subscriptionValidationError reports settings the firm must fix. incomplete means a
// required setting is missing or empty; otherwise a value is malformed.
type subscriptionValidationError struct {
	incomplete bool
	issues     []subscriptionIssue
}

func (e *subscriptionValidationError) Error() string {
	if e.incomplete {
		return errSubscriptionIncomplete.Error()
	}
	parts := make([]string, len(e.issues))
	for i, issue := range e.issues {
		parts[i] = issue.Field + ": " + issue.Message
	}
	return "Meet subscription settings are invalid: " + strings.Join(parts, "; ")
}

// validTarget reports whether a target resource is a Meet space or a Cloud Identity
// user in the resource form Workspace Events accepts.
func validTarget(target string) bool {
	for _, prefix := range []string{"//meet.googleapis.com/spaces/", "//cloudidentity.googleapis.com/users/"} {
		if rest, ok := strings.CutPrefix(target, prefix); ok {
			return rest != "" && !strings.Contains(rest, "/")
		}
	}
	return false
}

// checkSubscriptionSettings validates the two subscription settings. It returns the
// field-level issues, the parsed targets when the list is well formed, and whether a
// required setting is missing or empty (the "incomplete" case).
func checkSubscriptionSettings(topic, rawTargets string) (issues []subscriptionIssue, targets []string, incomplete bool) {
	topic = strings.TrimSpace(topic)
	rawTargets = strings.TrimSpace(rawTargets)
	if topic == "" {
		issues = append(issues, subscriptionIssue{Field: topicSetting, Message: "Pub/Sub topic is not set", Step: topicStep})
		incomplete = true
	} else if !topicPattern.MatchString(topic) {
		issues = append(issues, subscriptionIssue{Field: topicSetting, Message: "Pub/Sub topic must have the form projects/PROJECT/topics/TOPIC", Step: topicStep})
	}
	if rawTargets == "" {
		issues = append(issues, subscriptionIssue{Field: targetsSetting, Message: "Target resource list is not set", Step: targetsStep})
		incomplete = true
	} else {
		var parsed []string
		switch {
		case json.Unmarshal([]byte(rawTargets), &parsed) != nil:
			issues = append(issues, subscriptionIssue{Field: targetsSetting, Message: "Target resource list is not a JSON list of strings", Step: targetsStep})
		case len(parsed) == zero:
			issues = append(issues, subscriptionIssue{Field: targetsSetting, Message: "Target resource list is empty", Step: targetsStep})
			incomplete = true
		default:
			for i, target := range parsed {
				target = strings.TrimSpace(target)
				switch {
				case target == "":
					issues = append(issues, subscriptionIssue{Field: targetsSetting, Message: fmt.Sprintf("Target %d is empty", i+one), Step: targetsStep})
				case !validTarget(target):
					issues = append(issues, subscriptionIssue{Field: targetsSetting, Message: fmt.Sprintf("Target %d must be a Meet space (//meet.googleapis.com/spaces/ID) or a Cloud Identity user (//cloudidentity.googleapis.com/users/ID)", i+one), Step: targetsStep})
				}
			}
			targets = parsed
		}
	}
	return issues, targets, incomplete
}

// newDiagnosticRef builds an opaque reference for an unexpected failure, so the firm
// can quote it in support without exposing provider bodies or secrets. The module
// logs the same reference with the failure.
func newDiagnosticRef() string {
	b := make([]byte, sixteen)
	if _, err := rand.Read(b); err != nil {
		return "pg-sub-unknown"
	}
	return "pg-sub-" + hex.EncodeToString(b)
}

// subscriptionStateFor reads the persisted verification and checks that it still
// matches the live settings. If the settings changed since the last verification (or
// no verification has run yet), it reports "unverified" with the current live values
// so stale results are never shown for unchecked settings.
func (s *Server) subscriptionStateFor(ctx context.Context, values map[string]string) subscriptionState {
	currentTopic := strings.TrimSpace(values[topicSetting])
	currentRawTargets := strings.TrimSpace(values[targetsSetting])
	state := subscriptionState{
		Status:     subscriptionUnverified,
		Issues:     []subscriptionIssue{},
		Targets:    []string{},
		NextAction: "Create or renew the Meet subscription to verify the settings.",
		Topic:      currentTopic,
	}
	if targets, err := parseTargetList(currentRawTargets); err == nil && targets != nil {
		state.Targets = targets
	}
	if s.c.DB == nil {
		// No database (a unit harness, say): the tab reports unverified.
		return state
	}
	var status, nextAction, ref, savedTopic, savedTargets string
	var raw []byte
	var checked sql.NullTime
	err := s.c.DB.QueryRowContext(ctx, `SELECT status,issues,next_action,ref,topic,raw_targets,checked_at FROM subscription_setup_state WHERE id=$1`, one).
		Scan(&status, &raw, &nextAction, &ref, &savedTopic, &savedTargets, &checked)
	if err == nil {
		if savedTopic != currentTopic || savedTargets != currentRawTargets {
			state.NextAction = "Settings changed since the last verification. Create or renew the Meet subscription to verify the updated settings."
			return state
		}
		state.Status = status
		state.NextAction = nextAction
		state.Ref = ref
		_ = json.Unmarshal(raw, &state.Issues)
		if state.Issues == nil {
			state.Issues = []subscriptionIssue{}
		}
		if checked.Valid {
			t := checked.Time.UTC()
			state.CheckedAt = &t
		}
		if strings.TrimSpace(state.NextAction) == "" {
			state.NextAction = "Create or renew the Meet subscription to verify the settings."
		}
	}
	return state
}

// parseTargetList reads the target setting into its resource list.
func parseTargetList(raw string) ([]string, error) {
	var parsed []string
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &parsed) != nil {
		return nil, fmt.Errorf("target list is not a JSON list")
	}
	return parsed, nil
}

// saveSubscriptionState persists the result of one verification alongside the exact
// settings it checked, for the setup tab, the health tab and GET /api/setup. A
// persistence failure is logged, never shown as a provider body.
func (s *Server) saveSubscriptionState(ctx context.Context, topic, rawTargets string, err error) {
	now := s.now()
	state := subscriptionState{Status: subscriptionVerified, NextAction: "All targets are subscribed; renewals happen automatically.", CheckedAt: &now}
	var v *subscriptionValidationError
	switch {
	case err == nil:
	case errors.As(err, &v):
		state.Issues = v.issues
		if v.incomplete {
			state.Status = subscriptionIncomplete
			state.NextAction = "Fill in the missing settings above, then create or renew the Meet subscription again."
		} else {
			state.Status = subscriptionInvalid
			state.NextAction = "Fix the listed settings above, then create or renew the Meet subscription again."
		}
	default:
		state.Status = subscriptionUnavailable
		state.Ref = newDiagnosticRef()
		state.NextAction = "Google could not complete the subscription. Quote reference " + state.Ref + " and try again."
		s.c.Log.Printf("Meet subscription failed (%s)", state.Ref)
	}
	if state.Issues == nil {
		state.Issues = []subscriptionIssue{}
	}
	raw, marshalErr := json.Marshal(state.Issues)
	if marshalErr != nil {
		s.c.Log.Printf("Meet subscription state could not be encoded")
		return
	}
	if _, dbErr := s.c.DB.ExecContext(ctx, `INSERT INTO subscription_setup_state(id,status,issues,next_action,ref,topic,raw_targets,checked_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(id) DO UPDATE SET status=EXCLUDED.status,issues=EXCLUDED.issues,next_action=EXCLUDED.next_action,ref=EXCLUDED.ref,topic=EXCLUDED.topic,raw_targets=EXCLUDED.raw_targets,checked_at=EXCLUDED.checked_at,updated_at=EXCLUDED.updated_at`,
		one, state.Status, raw, state.NextAction, state.Ref, strings.TrimSpace(topic), strings.TrimSpace(rawTargets), state.CheckedAt, now); dbErr != nil {
		s.c.Log.Printf("Meet subscription state could not be saved")
	}
}
