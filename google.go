package phonegoogle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type googleClient struct {
	s     *Server
	calID string
}

func (s *Server) google(ctx context.Context) (*googleClient, error) {
	cal := s.setting(ctx, "calendar_id")
	if cal == "" {
		cal = "primary"
	}
	return &googleClient{s: s, calID: cal}, nil
}

type googleError struct{ status int }

func (e *googleError) Error() string { return "Google request failed" }
func googleStatus(err error) int {
	var e *googleError
	if errors.As(err, &e) {
		return e.status
	}
	return zero
}

func (g *googleClient) endpoint(path string) string {
	if g.s.c.GoogleBaseURL != "" {
		return strings.TrimRight(g.s.c.GoogleBaseURL, "/") + path
	}
	host := "https://www.googleapis.com"
	if strings.HasPrefix(path, "/v2/") {
		host = "https://meet.googleapis.com"
	}
	if strings.HasPrefix(path, "/admin/") {
		host = "https://admin.googleapis.com"
	}
	if strings.HasPrefix(path, "/v1/subscriptions") || strings.HasPrefix(path, "/v1/operations/") {
		host = "https://workspaceevents.googleapis.com"
	}
	if strings.HasPrefix(path, "/v1/projects/") {
		host = "https://pubsub.googleapis.com"
	}
	return host + path
}
func (g *googleClient) request(ctx context.Context, method, path string, in any) (*http.Response, error) {
	var raw []byte
	var err error
	if in != nil {
		raw, err = json.Marshal(in)
		if err != nil {
			return nil, err
		}
	}
	for attempt := zero; attempt < two; attempt++ {
		tok, err := g.s.accessToken(ctx, attempt > zero)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, g.endpoint(path), bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("Google request failed")
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if in != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := g.s.c.HTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("Google request failed")
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == zero {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			resp.Body.Close()
			g.s.c.Log.Printf("Google operation %s status %d", method, resp.StatusCode)
			return nil, &googleError{resp.StatusCode}
		}
		return resp, nil
	}
	return nil, fmt.Errorf("Google request failed")
}
func (g *googleClient) do(ctx context.Context, method, path string, in, out any) error {
	resp, err := g.request(ctx, method, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, int64(maxContractBodyBytes))).Decode(out) != nil {
		return fmt.Errorf("Google response could not be read")
	}
	return nil
}

type gcalEvent struct {
	ID             string         `json:"id"`
	Summary        string         `json:"summary"`
	Start          map[string]any `json:"start"`
	End            map[string]any `json:"end"`
	ConferenceData *struct {
		EntryPoints []struct {
			EntryPointType string `json:"entryPointType"`
			URI            string `json:"uri"`
		} `json:"entryPoints"`
		CreateRequest *struct {
			RequestID             string            `json:"requestId"`
			ConferenceSolutionKey map[string]string `json:"conferenceSolutionKey"`
		} `json:"createRequest,omitempty"`
	} `json:"conferenceData"`
}

func (g *googleClient) createMeetOnCalendar(ctx context.Context, eventID, topic, startRFC3339 string, durationMin int) (joinURL, meetingID string, err error) {
	end := startRFC3339
	if t, e := time.Parse(time.RFC3339, startRFC3339); e == nil {
		end = t.Add(minutesDuration(durationMin)).UTC().Format(time.RFC3339)
	}
	in := map[string]any{
		"id":      eventID,
		"summary": topic,
		"start":   map[string]any{"dateTime": startRFC3339},
		"end":     map[string]any{"dateTime": end},
		"conferenceData": map[string]any{
			"createRequest": map[string]any{
				"requestId":             "togavsu-" + eventID,
				"conferenceSolutionKey": map[string]string{"type": "hangoutsMeet"},
			},
		},
	}
	path := "/calendar/v3/calendars/" + url.PathEscape(g.calID) + "/events"
	var created gcalEvent
	if err := g.do(ctx, http.MethodPost, path+"?conferenceDataVersion=1", in, &created); err != nil {
		if googleStatus(err) != http.StatusConflict {
			return "", "", err
		}
		if err = g.do(ctx, http.MethodPatch, path+"/"+url.PathEscape(eventID)+"?conferenceDataVersion=1", in, &created); err != nil {
			return "", "", err
		}
	}
	joinURL, meetingID = meetFromEvent(created)
	if joinURL == "" {
		return "", "", fmt.Errorf("calendar event has no Meet join address")
	}
	return joinURL, meetingID, nil
}

func meetFromEvent(e gcalEvent) (joinURL, meetingID string) {
	if e.ConferenceData == nil {
		return "", e.ID
	}
	for _, ep := range e.ConferenceData.EntryPoints {
		if ep.EntryPointType == "video" && ep.URI != "" {
			joinURL = ep.URI
			break
		}
	}
	meetingID = e.ID
	if joinURL != "" {
		if i := strings.LastIndex(joinURL, "/"); i >= zero && i+one < len(joinURL) {
			meetingID = joinURL[i+one:]
		}
	}
	return joinURL, meetingID
}

type meetConference struct {
	Name      string `json:"name"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Space     string `json:"space"`
}

func (g *googleClient) conference(ctx context.Context, id string) (meetConference, error) {
	if !strings.HasPrefix(id, "conferenceRecords/") {
		id = "conferenceRecords/" + id
	}
	var out meetConference
	err := g.do(ctx, http.MethodGet, "/v2/"+id, nil, &out)
	return out, err
}

type voiceItem struct {
	ID struct {
		Time            string `json:"time"`
		UniqueQualifier string `json:"uniqueQualifier"`
		ApplicationName string `json:"applicationName"`
		CustomerID      string `json:"customerId"`
	} `json:"id"`
	Actor struct {
		Email string `json:"email"`
		// ProfileID is the actor's Directory user id, the provider_user_id staff_mapping lists.
		ProfileID string `json:"profileId"`
	} `json:"actor"`
	Events []struct {
		Name       string `json:"name"`
		Parameters []struct {
			Name     string      `json:"name"`
			Value    string      `json:"value"`
			IntValue json.Number `json:"intValue"`
		} `json:"parameters"`
	} `json:"events"`
}
type voiceList struct {
	Items         []voiceItem `json:"items"`
	NextPageToken string      `json:"nextPageToken"`
}

func (g *googleClient) listVoice(ctx context.Context, from, to, page string) (voiceList, error) {
	q := url.Values{}
	if from != "" {
		q.Set("startTime", from)
	}
	if to != "" {
		q.Set("endTime", to)
	}
	if page != "" {
		q.Set("pageToken", page)
	}
	var out voiceList
	err := g.do(ctx, http.MethodGet, "/admin/reports/v1/activity/users/all/applications/voice?"+q.Encode(), nil, &out)
	return out, err
}

type directoryUser struct {
	ID           string `json:"id"`
	PrimaryEmail string `json:"primaryEmail"`
	Name         struct {
		FullName string `json:"fullName"`
	} `json:"name"`
}

type directoryList struct {
	Users         []directoryUser `json:"users"`
	NextPageToken string          `json:"nextPageToken"`
}

// listUsers reads every page of the firm's Workspace Directory.
func (g *googleClient) listUsers(ctx context.Context) (directoryList, error) {
	var all directoryList
	q := url.Values{"customer": {"my_customer"}}
	for {
		var out directoryList
		if err := g.do(ctx, http.MethodGet, "/admin/directory/v1/users?"+q.Encode(), nil, &out); err != nil {
			return directoryList{}, err
		}
		all.Users = append(all.Users, out.Users...)
		if out.NextPageToken == "" {
			return all, nil
		}
		q.Set("pageToken", out.NextPageToken)
	}
}

// directoryUserID turns Meet's users/{id} into the Directory id staff_mapping lists.
func directoryUserID(user string) string {
	return strings.TrimPrefix(user, "users/")
}
