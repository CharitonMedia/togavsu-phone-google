package phonegoogle

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type meetParticipant struct {
	Name              string `json:"name"`
	EarliestStartTime string `json:"earliestStartTime"`
	LatestEndTime     string `json:"latestEndTime"`
	SignedinUser      struct {
		User        string `json:"user"`
		DisplayName string `json:"displayName"`
	} `json:"signedinUser"`
	AnonymousUser struct {
		DisplayName string `json:"displayName"`
	} `json:"anonymousUser"`
	PhoneUser struct {
		DisplayName string `json:"displayName"`
	} `json:"phoneUser"`
}

func (g *googleClient) listResources(ctx context.Context, path, field string) ([]json.RawMessage, error) {
	var all []json.RawMessage
	page := ""
	for {
		q := url.Values{}
		if page != "" {
			q.Set("pageToken", page)
		}
		var out map[string]json.RawMessage
		if err := g.do(ctx, http.MethodGet, path+"?"+q.Encode(), nil, &out); err != nil {
			return nil, err
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(out[field], &rows); err != nil {
			return nil, fmt.Errorf("Google response could not be read")
		}
		all = append(all, rows...)
		page = ""
		if raw := out["nextPageToken"]; raw != nil {
			if json.Unmarshal(raw, &page) != nil {
				return nil, fmt.Errorf("Google response could not be read")
			}
		}
		if page == "" {
			return all, nil
		}
	}
}
func (s *Server) ingestConference(ctx context.Context, id string) error {
	return s.ingestConferenceEvent(ctx, id, "google.workspace.meet.conference.v2.ended")
}
func (s *Server) ingestConferenceEvent(ctx context.Context, id, eventType string) error {
	g, err := s.google(ctx)
	if err != nil {
		return err
	}
	conf, err := g.conference(ctx, id)
	if err != nil {
		return err
	}
	var space struct {
		MeetingCode string `json:"meetingCode"`
	}
	if err = g.do(ctx, http.MethodGet, "/v2/"+conf.Space, nil, &space); err != nil {
		return err
	}
	host, topic, meetingType := "", "", "other"
	var scheduled sql.NullTime
	err = s.c.DB.QueryRowContext(ctx, `SELECT host_provider_user_id,topic,scheduled_start_at FROM meetings WHERE provider_meeting_id=$1`, space.MeetingCode).Scan(&host, &topic, &scheduled)
	if err == nil {
		meetingType = "scheduled"
	} else if err != sql.ErrNoRows {
		return err
	}
	var scheduledAt any
	if scheduled.Valid {
		scheduledAt = scheduled.Time.UTC().Format(time.RFC3339)
	}
	// The v2 Space resource does not expose an organizer. Unbooked meetings leave host unknown.
	base := map[string]any{"provider": ID, "source_event": eventType, "provider_meeting_id": space.MeetingCode, "provider_meeting_instance_id": conf.Name, "host_provider_user_id": host, "topic": topic, "meeting_type": meetingType, "scheduled_start_at": scheduledAt, "actual_start_at": conf.StartTime, "actual_end_at": nullable(conf.EndTime), "duration_minutes": conferenceMinutes(conf.StartTime, conf.EndTime)}
	parts, err := g.listResources(ctx, "/v2/"+conf.Name+"/participants", "participants")
	if err != nil {
		return err
	}
	// Signed-in participants carry users/{id}; the Directory gives the firm user's
	// email so the phone module can match people by email.
	emails := map[string]string{}
	for _, raw := range parts {
		var p meetParticipant
		if json.Unmarshal(raw, &p) != nil {
			return fmt.Errorf("Google participant could not be read")
		}
		if p.SignedinUser.User == "" {
			continue
		}
		list, err := g.listUsers(ctx)
		if err != nil {
			return err
		}
		for _, u := range list.Users {
			emails[u.ID] = u.PrimaryEmail
		}
		break
	}
	transcripts, err := g.listResources(ctx, "/v2/"+conf.Name+"/transcripts", "transcripts")
	if err != nil {
		return err
	}
	recordings, err := g.listResources(ctx, "/v2/"+conf.Name+"/recordings", "recordings")
	if err != nil {
		return err
	}
	speakers := map[string]string{}
	for _, raw := range parts {
		var p meetParticipant
		if json.Unmarshal(raw, &p) != nil {
			return fmt.Errorf("Google participant could not be read")
		}
		speakers[p.Name] = p.displayName()
	}
	text := ""
	var transcriptRef any
	for _, raw := range transcripts {
		var t struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		if json.Unmarshal(raw, &t) != nil {
			return fmt.Errorf("Google transcript could not be read")
		}
		if t.State != "FILE_GENERATED" {
			continue
		}
		entries, e := g.listResources(ctx, "/v2/"+t.Name+"/entries", "transcriptEntries")
		if e != nil {
			return e
		}
		for _, entry := range entries {
			var v struct {
				Text        string `json:"text"`
				Participant string `json:"participant"`
			}
			if json.Unmarshal(entry, &v) != nil {
				return fmt.Errorf("Google transcript could not be read")
			}
			if speaker := speakers[v.Participant]; speaker != "" {
				text += speaker + ": "
			}
			text += v.Text + "\n"
		}
	}
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO meet_conferences(name,provider_meeting_id,started_at,ended_at) VALUES($1,$2,$3,$4) ON CONFLICT(name) DO UPDATE SET ended_at=EXCLUDED.ended_at`, conf.Name, space.MeetingCode, conf.StartTime, nullable(conf.EndTime)); err != nil {
		return err
	}
	action := "meeting.ended"
	if strings.HasSuffix(eventType, ".started") {
		action = "meeting.started"
	}
	if err = s.enqueue(ctx, tx, conf.Name+":"+action, "meetings.provider.v1", action, base); err != nil {
		return err
	}
	for _, raw := range parts {
		var p meetParticipant
		if json.Unmarshal(raw, &p) != nil {
			return fmt.Errorf("Google participant could not be read")
		}
		userID := directoryUserID(p.SignedinUser.User)
		if _, err = tx.ExecContext(ctx, `INSERT INTO meeting_participants(provider_meeting_id,participant_id,provider_user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, space.MeetingCode, p.Name, userID); err != nil {
			return err
		}
		data := clone(base)
		data["action"] = "left"
		if p.LatestEndTime == "" {
			data["action"] = "joined"
		}
		data["participant_id"] = p.Name
		data["email"] = nullable(emails[userID])
		data["display_name"] = p.SignedinUser.DisplayName
		if data["display_name"] == "" {
			data["display_name"] = p.AnonymousUser.DisplayName
		}
		if data["display_name"] == "" {
			data["display_name"] = p.PhoneUser.DisplayName
		}
		data["join_time"] = p.EarliestStartTime
		data["leave_time"] = nullable(p.LatestEndTime)
		data["provider_user_id"] = userID
		if err = s.enqueue(ctx, tx, conf.Name+":participant:"+p.Name+":"+data["action"].(string), "meetings.provider.v1", "meeting.participant", data); err != nil {
			return err
		}
	}
	if strings.TrimSpace(text) != "" {
		ref := "transcript:" + conf.Name
		if _, err = tx.ExecContext(ctx, `INSERT INTO artifacts(ref,kind,content_type,body,created_at) VALUES($1,'transcript','text/plain',$2,$3) ON CONFLICT(ref) DO UPDATE SET body=EXCLUDED.body`, ref, []byte(text), s.now()); err != nil {
			return err
		}
		transcriptRef = ref
	}
	refs := []any{}
	for _, raw := range recordings {
		var r struct {
			Name             string `json:"name"`
			DriveDestination struct {
				File string `json:"file"`
			} `json:"driveDestination"`
		}
		if json.Unmarshal(raw, &r) != nil {
			return fmt.Errorf("Google recording could not be read")
		}
		if r.DriveDestination.File == "" {
			continue
		}
		ref := "recording:" + r.Name
		if _, err = tx.ExecContext(ctx, `INSERT INTO artifacts(ref,kind,content_type,body,created_at,drive_file_id) VALUES($1,'video','video/mp4',$2,$3,$4) ON CONFLICT DO NOTHING`, ref, []byte{}, s.now(), r.DriveDestination.File); err != nil {
			return err
		}
		refs = append(refs, map[string]any{"ref": ref, "kind": "video"})
	}
	if len(refs) > zero || transcriptRef != nil {
		rec := clone(base)
		rec["recording_refs"] = refs
		rec["transcript_ref"] = transcriptRef
		rec["summary_ref"] = nil
		// Key by each artifact set so later fileGenerated notices enrich an ended conference.
		artifactKey, _ := json.Marshal(refs)
		if err = s.enqueue(ctx, tx, conf.Name+":recording:"+string(artifactKey)+fmt.Sprint(transcriptRef), "meetings.provider.v1", "meeting.recording.ready", rec); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO health_state(id,last_meet_event_at,updated_at) VALUES($1,$2,$2) ON CONFLICT(id) DO UPDATE SET last_meet_event_at=EXCLUDED.last_meet_event_at`, one, s.now()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return nil
}

// conferenceMinutes is the whole minutes from start to end, rounded up, or nil while the
// conference is open or its times are unreadable.
func conferenceMinutes(start, end string) any {
	from, e1 := time.Parse(time.RFC3339Nano, start)
	to, e2 := time.Parse(time.RFC3339Nano, end)
	if e1 != nil || e2 != nil || to.Before(from) {
		return nil
	}
	secs := int(to.Sub(from) / secondsDuration(one))
	return (secs + sixty - one) / sixty
}
func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}
func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func (s *Server) apiIngestConference(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConferenceID string `json:"conference_id"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ConferenceID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "conference_id is required"})
		return
	}
	if s.ingestConference(r.Context(), in.ConferenceID) != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "Meet conference could not be imported"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *Server) apiVoiceSync(w http.ResponseWriter, r *http.Request) {
	n, err := s.importVoice(r.Context(), false)
	writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "imported": n, "voice_capture_available": s.voiceCaptureSetting(r.Context()), "message": "Voice sync complete; see health for capture availability"})
}

func (p meetParticipant) displayName() string {
	if p.SignedinUser.DisplayName != "" {
		return p.SignedinUser.DisplayName
	}
	if p.AnonymousUser.DisplayName != "" {
		return p.AnonymousUser.DisplayName
	}
	return p.PhoneUser.DisplayName
}
