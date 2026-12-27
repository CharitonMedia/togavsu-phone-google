package phonegoogle

import (
	"strings"
	"testing"
)

// The validation rules behind the setup tab's setup steps: missing, malformed and
// well formed subscription settings.
func TestCheckSubscriptionSettings(t *testing.T) {
	cases := []struct {
		name       string
		topic      string
		targets    string
		incomplete bool
		issues     []string // substrings each issue message must contain
		targetsOut int
	}{
		{
			name: "complete settings", topic: "projects/synthetic/topics/meet",
			targets:    `["//meet.googleapis.com/spaces/synthetic","//cloudidentity.googleapis.com/users/user-1"]`,
			targetsOut: 2,
		},
		{
			name: "missing topic", topic: "", targets: `["//meet.googleapis.com/spaces/synthetic"]`,
			incomplete: true, issues: []string{"Pub/Sub topic is not set"}, targetsOut: 1,
		},
		{
			name: "whitespace topic", topic: "   ", targets: `["//meet.googleapis.com/spaces/synthetic"]`,
			incomplete: true, issues: []string{"Pub/Sub topic is not set"}, targetsOut: 1,
		},
		{
			name: "malformed topic", topic: "synthetic", targets: `["//meet.googleapis.com/spaces/synthetic"]`,
			issues: []string{"projects/PROJECT/topics/TOPIC"}, targetsOut: 1,
		},
		{
			name: "topic with a slash in a part", topic: "projects/synthetic/topics/a/b",
			targets: `["//meet.googleapis.com/spaces/synthetic"]`,
			issues:  []string{"projects/PROJECT/topics/TOPIC"}, targetsOut: 1,
		},
		{
			name: "missing targets", topic: "projects/synthetic/topics/meet", targets: "",
			incomplete: true, issues: []string{"Target resource list is not set"},
		},
		{
			name: "whitespace targets", topic: "projects/synthetic/topics/meet", targets: "   ",
			incomplete: true, issues: []string{"Target resource list is not set"},
		},
		{
			name: "empty list", topic: "projects/synthetic/topics/meet", targets: "[]",
			incomplete: true, issues: []string{"Target resource list is empty"},
		},
		{
			name: "not a JSON list", topic: "projects/synthetic/topics/meet", targets: "invalid",
			issues: []string{"not a JSON list"},
		},
		{
			name: "numbers are not targets", topic: "projects/synthetic/topics/meet", targets: `[1]`,
			issues: []string{"not a JSON list"},
		},
		{
			name: "blank entry", topic: "projects/synthetic/topics/meet", targets: `["  "]`,
			issues: []string{"Target 1 is empty"}, targetsOut: 1,
		},
		{
			name: "foreign target", topic: "projects/synthetic/topics/meet", targets: `["https://example.com/x"]`,
			issues: []string{"Target 1 must be a Meet space", "Cloud Identity user"}, targetsOut: 1,
		},
		{
			name: "spaces in a target id", topic: "projects/synthetic/topics/meet", targets: `["//meet.googleapis.com/spaces/a/b"]`,
			issues: []string{"Target 1 must be a Meet space", "Cloud Identity user"}, targetsOut: 1,
		}, {
			name: "surrounding whitespace is trimmed", topic: " projects/synthetic/topics/meet ",
			targets:    `[" //meet.googleapis.com/spaces/synthetic "]`,
			targetsOut: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			issues, targets, incomplete := checkSubscriptionSettings(c.topic, c.targets)
			if incomplete != c.incomplete {
				t.Fatalf("incomplete = %v, want %v", incomplete, c.incomplete)
			}
			if len(targets) != c.targetsOut {
				t.Fatalf("targets = %v, want %d", targets, c.targetsOut)
			}
			joined := ""
			for _, issue := range issues {
				joined += issue.Message + " "
				if issue.Field == "" || issue.Step == "" {
					t.Fatalf("issue lacks a field or a step: %+v", issue)
				}
			}
			if len(c.issues) == zero && len(issues) != zero {
				t.Fatalf("issues = %+v, want none", issues)
			}
			if len(c.issues) > zero && len(issues) == zero {
				t.Fatalf("issues = none, want one to contain %q", c.issues[zero])
			}
			for _, want := range c.issues {
				if !strings.Contains(joined, want) {
					t.Fatalf("issues = %+v, want one to contain %q", issues, want)
				}
			}
		})
	}
}

func TestValidTarget(t *testing.T) {
	for _, good := range []string{"//meet.googleapis.com/spaces/abc", "//cloudidentity.googleapis.com/users/u-1", "//cloudidentity.googleapis.com/users/someone@example.com"} {
		if !validTarget(good) {
			t.Fatalf("%q rejected", good)
		}
	}
	for _, bad := range []string{"", "//meet.googleapis.com/spaces/", "//meet.googleapis.com/spaces/a/b", "https://meet.googleapis.com/spaces/abc", "//example.com/spaces/abc", "invalid"} {
		if validTarget(bad) {
			t.Fatalf("%q accepted", bad)
		}
	}
}

// The exact refusal the JSON call keeps for missing settings, and a message that
// names the fields for malformed ones.
func TestSubscriptionValidationErrorMessages(t *testing.T) {
	incomplete := &subscriptionValidationError{incomplete: true, issues: []subscriptionIssue{{Field: "workspace_events_topic", Message: "Pub/Sub topic is not set"}}}
	if incomplete.Error() != "Meet subscription settings are incomplete" {
		t.Fatalf("incomplete message: %q", incomplete.Error())
	}
	invalid := &subscriptionValidationError{issues: []subscriptionIssue{
		{Field: "workspace_events_topic", Message: "Pub/Sub topic must have the form projects/PROJECT/topics/TOPIC"},
		{Field: "workspace_events_targets", Message: "Target resource list is not a JSON list of strings"},
	}}
	msg := invalid.Error()
	if !strings.Contains(msg, "Meet subscription settings are invalid") || !strings.Contains(msg, "workspace_events_topic") || !strings.Contains(msg, "workspace_events_targets") {
		t.Fatalf("invalid message: %q", msg)
	}
}

// The diagnostic reference is opaque, prefixed, and never repeats.
func TestNewDiagnosticRef(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		ref := newDiagnosticRef()
		if !strings.HasPrefix(ref, "pg-sub-") || len(ref) != len("pg-sub-")+32 {
			t.Fatalf("ref %q", ref)
		}
		if seen[ref] {
			t.Fatal("reference repeated")
		}
		seen[ref] = true
	}
}
