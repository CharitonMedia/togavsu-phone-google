// Package googlefake is a local stand-in for Google Calendar, Meet, Admin Reports
// Voice, and Directory. Every acceptance test uses it; helpers refuse any other host.
package googlefake

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server is an in-process fake Google API.
type Server struct {
	mu                                     sync.Mutex
	srv                                    *httptest.Server
	token                                  string
	calendarID                             string
	events                                 map[string]CalendarEvent
	conferences                            map[string]Conference
	artifacts                              map[string][]byte
	voice                                  []VoiceActivity
	users                                  []DirectoryUser
	voiceStatus                            int
	key                                    *rsa.PrivateKey
	cert                                   string
	clientID, clientSecret, refreshToken   string
	tokenCalls                             int
	apiCalls                               int
	rejectOnce                             bool
	pageSize                               int
	FailConference                         bool
	subscriptionFailure                    bool
	SubscriptionCalls                      int
	LastVoiceFrom, LastVoiceTo             string
	notices                                map[string]json.RawMessage
	ackCount                               int
	ackObserver                            func([]string) bool
	certCalls, conferenceCalls, entryCalls int
	subscriptions                          map[string]workspaceSubscription
	driveMetadataCalls, driveMediaCalls    int
	renewed                                map[string]bool
}

type workspaceSubscription struct {
	Name       string   `json:"name"`
	Target     string   `json:"targetResource"`
	EventTypes []string `json:"eventTypes"`
}

// CalendarEvent is one Google Calendar event with optional Meet conference data.
type CalendarEvent struct {
	ID             string          `json:"id"`
	Summary        string          `json:"summary"`
	Start          map[string]any  `json:"start"`
	End            map[string]any  `json:"end"`
	ConferenceData *ConferenceData `json:"conferenceData,omitempty"`
}

// ConferenceData is Google Calendar conferenceData for Meet.
type ConferenceData struct {
	EntryPoints        []EntryPoint   `json:"entryPoints"`
	ConferenceSolution map[string]any `json:"conferenceSolution,omitempty"`
	CreateRequest      *CreateRequest `json:"createRequest,omitempty"`
}

// EntryPoint is a Meet join entry.
type EntryPoint struct {
	EntryPointType string `json:"entryPointType"`
	URI            string `json:"uri"`
}

// CreateRequest asks Calendar to mint a Meet conference.
type CreateRequest struct {
	RequestID             string            `json:"requestId"`
	ConferenceSolutionKey map[string]string `json:"conferenceSolutionKey"`
}

// Conference is a Meet conference record (REST).
type Conference struct {
	Name            string        `json:"name"`
	MeetingCode     string        `json:"meetingCode"`
	StartTime       string        `json:"startTime"`
	EndTime         string        `json:"endTime"`
	Participants    []Participant `json:"participants"`
	Transcript      string        `json:"transcript,omitempty"`
	TranscriptState string
	Recording       []byte
}

// Participant is one Meet participant.
type Participant struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	User        string `json:"user"`
	JoinTime    string
	LeaveTime   string
}

// VoiceActivity is one Admin Reports Voice log activity.
type VoiceActivity struct {
	ID        string `json:"id"`
	Actor     string `json:"actor"`
	EventName string `json:"eventName"`
	Time      string `json:"time"`
	Source    string `json:"source"`
	Dest      string `json:"destination"`
	Duration  int64  `json:"durationMs"`
}

// DirectoryUser is one Workspace user for staff_mapping.
type DirectoryUser struct {
	ID    string `json:"id"`
	Email string `json:"primaryEmail"`
	Name  string `json:"fullName"`
}

// New starts the fake on a loopback listener.
const (
	zero         = int(0)
	one          = zero + 1
	two          = one + one
	three        = two + one
	ten          = two * (three + two)
	tokenSeconds = (ten * (three + three)) * (ten * (three + three))
	rsaBits      = one << (ten + one)
	serialBits   = one << (three + two + two)
	randomBytes  = one << (three + two)
)

func seconds(n int) time.Duration {
	d, e := time.ParseDuration(strconv.Itoa(n) + "s")
	if e != nil {
		panic(e)
	}
	return d
}
func New() *Server {
	s := &Server{

		calendarID:    "primary",
		notices:       map[string]json.RawMessage{},
		subscriptions: map[string]workspaceSubscription{},
		renewed:       map[string]bool{},
		events:        map[string]CalendarEvent{},
		conferences:   map[string]Conference{},
		artifacts:     map[string][]byte{},
		// Three users so the Directory list pages (pageSize is two).
		users: []DirectoryUser{
			{ID: "g-user-jordan", Email: "jordan.testwell@example.com", Name: "Jordan Testwell"},
			{ID: "g-user-avery", Email: "avery.sample@example.com", Name: "Avery Sample"},
			{ID: "g-user-riley", Email: "riley.placeholder@example.com", Name: "Riley Placeholder"},
		},
	}
	key, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		panic(err)
	}
	s.key = key
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(int64(one)), uint(serialBits)))
	if err != nil {
		panic(err)
	}
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Synthetic PubSub"}, NotBefore: time.Now().Add(-seconds(tokenSeconds)), NotAfter: time.Now().Add(seconds(tokenSeconds))}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	s.cert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	s.clientID = randomValue()
	s.clientSecret = randomValue()
	s.refreshToken = randomValue()
	s.pageSize = two
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", s.tokenHandler)
	mux.HandleFunc("POST /calendar/v3/calendars/{cal}/events", s.createEvent)
	mux.HandleFunc("PATCH /calendar/v3/calendars/{cal}/events/{id}", s.patchEvent)
	mux.HandleFunc("GET /calendar/v3/calendars/{cal}/events/{id}", s.getEvent)
	mux.HandleFunc("GET /v2/conferenceRecords/{id}", s.getConference)
	mux.HandleFunc("GET /v2/conferenceRecords/{id}/{collection}", s.collection)
	mux.HandleFunc("GET /v2/conferenceRecords/{id}/transcripts/{transcript}/entries", s.entries)
	mux.HandleFunc("GET /v2/spaces/{id}", s.space)
	mux.HandleFunc("GET /drive/v3/files/{id}", s.drive)
	mux.HandleFunc("GET /oauth2/v1/certs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.certCalls++
		w.Header().Set("Cache-Control", "public, max-age=60")
		_ = json.NewEncoder(w).Encode(map[string]string{"synthetic": s.cert})
	})
	mux.HandleFunc("POST /v1/projects/{project}/subscriptions/{subscription}", s.pubsub)
	mux.HandleFunc("POST /v1/subscriptions", s.subscription)
	mux.HandleFunc("GET /v1/subscriptions", s.listSubscriptions)
	mux.HandleFunc("PATCH /v1/subscriptions/{id}", s.subscription)
	mux.HandleFunc("GET /admin/reports/v1/activity/users/all/applications/voice", s.listVoice)
	mux.HandleFunc("GET /admin/directory/v1/users", s.listUsers)
	mux.HandleFunc("GET /artifacts/{ref}", s.getArtifact)
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" && r.URL.Path != "/oauth2/v1/certs" {
			s.mu.Lock()
			s.apiCalls++
			valid := s.token != "" && r.Header.Get("Authorization") == "Bearer "+s.token
			if s.rejectOnce {
				s.rejectOnce = false
				valid = false
			}
			s.mu.Unlock()
			if !valid {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}))
	return s
}

// URL is the fake's base URL (loopback only).
func (s *Server) URL() string { return s.srv.URL }

// Close shuts the fake down.
func (s *Server) Close() { s.srv.Close() }

// Token is the bearer token the fake accepts.
func (s *Server) Token() string { s.mu.Lock(); defer s.mu.Unlock(); return s.token }

// SetVoiceAvailable toggles whether Voice activities.list succeeds with data.
func (s *Server) SetVoiceAvailable(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voiceStatus = zero
	if !ok {
		s.voiceStatus = http.StatusForbidden
	}
}

// SetVoiceStatus selects a synthetic Reports API failure; zero restores success.
func (s *Server) SetVoiceStatus(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voiceStatus = status
}

// PutConference stores a Meet conference record.
func (s *Server) PutConference(c Conference) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conferences[strings.TrimPrefix(c.Name, "conferenceRecords/")] = c
	if c.Transcript != "" {
		ref := "transcript:" + c.Name
		s.artifacts[ref] = []byte(c.Transcript)
	}
}

// PutVoice appends Voice log activities.
func (s *Server) PutVoice(items ...VoiceActivity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voice = append(s.voice, items...)
}

// Event returns a calendar event by id.
func (s *Server) Event(id string) (CalendarEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.events[id]
	return e, ok
}

func randomValue() string {
	raw := make([]byte, randomBytes)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
func (s *Server) OAuthSettings() map[string]string {
	return map[string]string{"auth_mode": "oauth", "oauth_client_id": s.clientID, "oauth_client_secret": s.clientSecret, "oauth_refresh_token": s.refreshToken}
}
func (s *Server) ServiceAccountJSON() string {
	der, err := x509.MarshalPKCS8PrivateKey(s.key)
	if err != nil {
		panic(err)
	}
	raw, _ := json.Marshal(map[string]string{"client_email": "service@example.com", "private_key_id": "synthetic", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": "https://oauth2.googleapis.com/token"})
	return string(raw)
}
func (s *Server) Counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenCalls, s.apiCalls
}
func (s *Server) RejectNext()       { s.mu.Lock(); defer s.mu.Unlock(); s.rejectOnce = true }
func (s *Server) SetPageSize(n int) { s.mu.Lock(); defer s.mu.Unlock(); s.pageSize = n }
func (s *Server) tokenHandler(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	valid := false
	switch r.Form.Get("grant_type") {
	case "refresh_token":
		valid = r.Form.Get("client_id") == s.clientID && r.Form.Get("client_secret") == s.clientSecret && r.Form.Get("refresh_token") == s.refreshToken
	case "urn:ietf:params:oauth:grant-type:jwt-bearer":
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if len(parts) == three {
			var claims struct {
				Issuer   string `json:"iss"`
				Subject  string `json:"sub"`
				Audience string `json:"aud"`
				Scope    string `json:"scope"`
				Expiry   int64  `json:"exp"`
			}
			b, e := base64.RawURLEncoding.DecodeString(parts[one])
			if e == nil && json.Unmarshal(b, &claims) == nil {
				sig, e := base64.RawURLEncoding.DecodeString(parts[two])
				sum := sha256.Sum256([]byte(parts[zero] + "." + parts[one]))
				valid = e == nil && rsa.VerifyPKCS1v15(&s.key.PublicKey, crypto.SHA256, sum[:], sig) == nil && claims.Issuer == "service@example.com" && claims.Subject == "jordan.testwell@example.com" && claims.Audience == "https://oauth2.googleapis.com/token" && claims.Expiry > time.Now().Unix() && claims.Scope == "https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/meetings.space.readonly https://www.googleapis.com/auth/drive.meet.readonly https://www.googleapis.com/auth/admin.reports.audit.readonly https://www.googleapis.com/auth/admin.directory.user.readonly https://www.googleapis.com/auth/pubsub"
			}
		}
	}
	if !valid {
		http.Error(w, "Invalid grant", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenCalls++
	s.token = randomValue()
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": s.token, "token_type": "Bearer", "expires_in": tokenSeconds})
}

func (s *Server) createEvent(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var in CalendarEvent
	_ = json.Unmarshal(body, &in)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(in.ID) < three+two || len(in.ID) > one<<(ten) || !regexp.MustCompile(`^[0-9a-v]+$`).MatchString(in.ID) {
		http.Error(w, "Invalid event id", http.StatusBadRequest)
		return
	}
	if _, ok := s.events[in.ID]; ok {
		http.Error(w, "Conflict", http.StatusConflict)
		return
	}
	s.applyConference(&in)
	s.events[in.ID] = in
	_ = json.NewEncoder(w).Encode(in)
}

func (s *Server) patchEvent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, _ := io.ReadAll(r.Body)
	var patch CalendarEvent
	_ = json.Unmarshal(body, &patch)
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.events[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if patch.Summary != "" {
		cur.Summary = patch.Summary
	}
	if patch.Start != nil {
		cur.Start = patch.Start
	}
	if patch.End != nil {
		cur.End = patch.End
	}
	if patch.ConferenceData != nil {
		cur.ConferenceData = patch.ConferenceData
	}
	s.applyConference(&cur)
	s.events[id] = cur
	_ = json.NewEncoder(w).Encode(cur)
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.events[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(e)
}

func (s *Server) applyConference(e *CalendarEvent) {
	if e.ConferenceData == nil || e.ConferenceData.CreateRequest == nil {
		return
	}
	sum := sha256.Sum256([]byte(e.ID))
	letters := make([]byte, ten)
	alphabet := "abcdefghijklmnop"
	for i := range letters {
		letters[i] = alphabet[int(sum[i])&(ten+three+two)]
	}
	code := string(letters[:three]) + "-" + string(letters[three:three+two+two]) + "-" + string(letters[three+two+two:])
	uri := "https://meet.google.com/" + code
	e.ConferenceData.EntryPoints = []EntryPoint{{EntryPointType: "video", URI: uri}}
	e.ConferenceData.ConferenceSolution = map[string]any{"name": "Google Meet", "key": map[string]string{"type": "hangoutsMeet"}}
	e.ConferenceData.CreateRequest = nil
}

func (s *Server) getConference(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conferenceCalls++
	c, ok := s.conferences[id]
	if !ok {
		// Also accept bare meeting codes.
		for _, v := range s.conferences {
			if v.MeetingCode == id || strings.HasSuffix(v.Name, "/"+id) {
				c, ok = v, true
				break
			}
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if s.FailConference {
		http.Error(w, "Synthetic upstream failure secret body", http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"name": "conferenceRecords/" + strings.TrimPrefix(c.Name, "conferenceRecords/"), "startTime": c.StartTime, "endTime": c.EndTime, "space": "spaces/" + strings.TrimPrefix(c.Name, "conferenceRecords/")})
}

func (s *Server) listVoice(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.voiceStatus != zero {
		http.Error(w, "Synthetic Voice reports refusal", s.voiceStatus)
		return
	}
	s.LastVoiceFrom = r.URL.Query().Get("startTime")
	s.LastVoiceTo = r.URL.Query().Get("endTime")
	items := make([]map[string]any, zero, len(s.voice))
	for _, v := range s.voice {
		if from, e := time.Parse(time.RFC3339Nano, s.LastVoiceFrom); e == nil {
			at, _ := time.Parse(time.RFC3339Nano, v.Time)
			if at.Before(from) {
				continue
			}
		}
		if to, e := time.Parse(time.RFC3339Nano, s.LastVoiceTo); e == nil {
			at, _ := time.Parse(time.RFC3339Nano, v.Time)
			if at.After(to) {
				continue
			}
		}
		items = append(items, map[string]any{
			"id":    map[string]string{"uniqueQualifier": v.ID, "time": v.Time, "applicationName": "voice", "customerId": "synthetic"},
			"actor": map[string]any{"email": v.Actor, "profileId": s.profileID(v.Actor)},
			"events": []map[string]any{{
				"name": v.EventName,
				"type": "call",
				"parameters": []map[string]any{
					{"name": "call_source", "value": v.Source},
					{"name": "call_destination", "value": v.Dest},
					{"name": "duration_milliseconds", "intValue": fmt.Sprint(v.Duration)},
				},
			}},
		})
	}
	s.writePage(w, r, "items", items)
}

// profileID is the Directory id Reports puts on an actor; callers hold s.mu.
func (s *Server) profileID(email string) string {
	for _, u := range s.users {
		if u.Email == email {
			return u.ID
		}
	}
	return ""
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := make([]map[string]any, zero, len(s.users))
	for _, u := range s.users {
		users = append(users, map[string]any{
			"id":           u.ID,
			"primaryEmail": u.Email,
			"name":         map[string]any{"fullName": u.Name},
		})
	}
	s.writePage(w, r, "users", users)
}

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.artifacts[ref]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(b)
}

func (s *Server) writePage(w http.ResponseWriter, r *http.Request, field string, items []map[string]any) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	if offset < zero || offset > len(items) {
		http.Error(w, "Invalid page", http.StatusBadRequest)
		return
	}
	end := offset + s.pageSize
	if end > len(items) {
		end = len(items)
	}
	out := map[string]any{field: items[offset:end]}
	if end < len(items) {
		out["nextPageToken"] = strconv.Itoa(end)
	}
	_ = json.NewEncoder(w).Encode(out)
}
func (s *Server) space(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conferences[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"name": "spaces/" + r.PathValue("id"), "meetingCode": c.MeetingCode})
}
func (s *Server) collection(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conferences[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	items := []map[string]any{}
	parent := "conferenceRecords/" + r.PathValue("id")
	switch r.PathValue("collection") {
	case "participants":
		for _, p := range c.Participants {
			join, leave := p.JoinTime, p.LeaveTime
			if join == "" {
				join = c.StartTime
			}
			if leave == "" {
				leave = c.EndTime
			}
			item := map[string]any{"name": parent + "/participants/" + p.Name, "earliestStartTime": join, "latestEndTime": leave}
			// Meet names a signed-in user users/{id}, the Directory id; guests are anonymous.
			if p.User != "" {
				item["signedinUser"] = map[string]string{"user": "users/" + p.User, "displayName": p.DisplayName}
			} else {
				item["anonymousUser"] = map[string]string{"displayName": p.DisplayName}
			}
			items = append(items, item)
		}
	case "transcripts":
		if c.Transcript != "" {
			state := c.TranscriptState
			if state == "" {
				state = "FILE_GENERATED"
			}
			items = append(items, map[string]any{"name": parent + "/transcripts/t1", "state": state})
		}
	case "recordings":
		if len(c.Recording) > zero {
			items = append(items, map[string]any{"name": parent + "/recordings/r1", "state": "FILE_GENERATED", "driveDestination": map[string]string{"file": r.PathValue("id")}})
		}
	default:
		http.NotFound(w, r)
		return
	}
	s.writePage(w, r, r.PathValue("collection"), items)
}
func (s *Server) entries(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conferences[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	items := []map[string]any{}
	s.entryCalls++
	for i, line := range strings.Split(c.Transcript, "\n") {
		speaker, text, found := strings.Cut(line, ": ")
		participant := ""
		if found {
			for _, p := range c.Participants {
				if p.DisplayName == speaker {
					participant = "conferenceRecords/" + r.PathValue("id") + "/participants/" + p.Name
				}
			}
		} else {
			text = line
		}
		items = append(items, map[string]any{"name": fmt.Sprintf("conferenceRecords/%s/transcripts/t1/entries/%d", r.PathValue("id"), i), "participant": participant, "text": text})
	}
	s.writePage(w, r, "transcriptEntries", items)
}
func (s *Server) drive(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conferences[r.PathValue("id")]
	if !ok || len(c.Recording) == zero {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("fields") == "size" {
		s.driveMetadataCalls++
		_ = json.NewEncoder(w).Encode(map[string]string{"size": strconv.Itoa(len(c.Recording))})
		return
	}
	if r.URL.Query().Get("alt") != "media" {
		http.Error(w, "Expected size metadata or media", http.StatusBadRequest)
		return
	}
	s.driveMediaCalls++
	w.Header().Set("Content-Type", "video/mp4")
	_, _ = w.Write(c.Recording)
}
func (s *Server) subscription(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subscriptionFailure {
		// A provider failure with a body that must never reach a firm's screen.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"synthetic provider detail that must not leak"}}`))
		return
	}
	var in map[string]any
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "Invalid subscription", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPost {
		if in["targetResource"] == nil || in["notificationEndpoint"] == nil || in["payloadOptions"] != nil {
			http.Error(w, "Missing target/topic", http.StatusBadRequest)
			return
		}
	}
	s.SubscriptionCalls++
	name := r.PathValue("id")
	if r.Method == http.MethodPost {
		name = fmt.Sprintf("synthetic-%d", s.SubscriptionCalls)
		target := in["targetResource"].(string)
		for _, existing := range s.subscriptions {
			if existing.Target == target {
				http.Error(w, "ALREADY_EXISTS", http.StatusConflict)
				return
			}
		}
		var eventTypes []string
		for _, eventType := range in["eventTypes"].([]any) {
			eventTypes = append(eventTypes, eventType.(string))
		}
		s.subscriptions[name] = workspaceSubscription{Name: "subscriptions/" + name, Target: target, EventTypes: eventTypes}
	} else {
		if s.subscriptions[name].Target == "" {
			http.NotFound(w, r)
			return
		}
		s.renewed[s.subscriptions[name].Target] = true
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"name": "operations/synthetic", "done": true, "response": map[string]string{"name": "subscriptions/" + name, "expireTime": time.Now().AddDate(zero, zero, one).UTC().Format(time.RFC3339)}})
}
func (s *Server) listSubscriptions(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	filter := r.URL.Query().Get("filter")
	target := regexp.MustCompile(`target_resource=("[^"\\]*(?:\\.[^"\\]*)*")`).FindStringSubmatch(filter)
	events := regexp.MustCompile(`event_types:"([^"]+)"`).FindAllStringSubmatch(filter, -one)
	if len(target) != two || len(events) == zero {
		http.Error(w, "target_resource and event_types filter required", http.StatusBadRequest)
		return
	}
	targetName, err := strconv.Unquote(target[one])
	if err != nil {
		http.Error(w, "Invalid target filter", http.StatusBadRequest)
		return
	}
	// Stable ordering makes pagination deterministic.
	names := make([]string, zero, len(s.subscriptions))
	for name := range s.subscriptions {
		names = append(names, name)
	}
	sort.Strings(names)
	items := []map[string]any{}
	for _, name := range names {
		sub := s.subscriptions[name]
		if sub.Target != targetName {
			continue
		}
		for _, event := range events {
			if slices.Contains(sub.EventTypes, event[one]) {
				items = append(items, map[string]any{"name": sub.Name, "targetResource": sub.Target, "eventTypes": sub.EventTypes})
				break
			}
		}
	}
	s.writePage(w, r, "subscriptions", items)
}

func (s *Server) PushJWT(audience, email string) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "synthetic"})
	c, _ := json.Marshal(map[string]any{"iss": "https://accounts.google.com", "aud": audience, "email": email, "email_verified": true, "iat": time.Now().Unix(), "exp": time.Now().Add(seconds(tokenSeconds)).Unix()})
	msg := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	sum := sha256.Sum256([]byte(msg))
	sig, e := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, sum[:])
	if e != nil {
		panic(e)
	}
	return msg + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (s *Server) SetConferenceFailure(v bool) { s.mu.Lock(); defer s.mu.Unlock(); s.FailConference = v }
func (s *Server) SetSubscriptionFailure(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscriptionFailure = v
}
func (s *Server) SubscriptionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.SubscriptionCalls
}
func (s *Server) VoiceRange() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.LastVoiceFrom, s.LastVoiceTo
}

func (s *Server) QueueNotice(ackID string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var envelope struct {
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		panic("invalid synthetic notice")
	}
	s.notices[ackID] = envelope.Message
}
func (s *Server) SetAckObserver(observer func([]string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ackObserver = observer
}
func (s *Server) AckCount() int           { s.mu.Lock(); defer s.mu.Unlock(); return s.ackCount }
func (s *Server) CertCount() int          { s.mu.Lock(); defer s.mu.Unlock(); return s.certCalls }
func (s *Server) ConferenceCount() int    { s.mu.Lock(); defer s.mu.Unlock(); return s.conferenceCalls }
func (s *Server) EntryCount() int         { s.mu.Lock(); defer s.mu.Unlock(); return s.entryCalls }
func (s *Server) RenewedTargetCount() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.renewed) }
func (s *Server) pubsub(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.HasSuffix(r.PathValue("subscription"), ":pull"):
		var input struct {
			Max int `json:"maxMessages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		if input.Max < one {
			http.Error(w, "maxMessages required", http.StatusBadRequest)
			return
		}
		messages := []map[string]any{}
		for ackID, body := range s.notices {
			if len(messages) >= input.Max {
				break
			}
			messages = append(messages, map[string]any{"ackId": ackID, "message": body})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"receivedMessages": messages})
	case strings.HasSuffix(r.PathValue("subscription"), ":acknowledge"):
		var input struct {
			IDs []string `json:"ackIds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		if s.ackObserver != nil && !s.ackObserver(input.IDs) {
			http.Error(w, "ack before durable receipt", http.StatusBadRequest)
			return
		}
		for _, id := range input.IDs {
			if _, ok := s.notices[id]; ok {
				s.ackCount++
				delete(s.notices, id)
			}
		}
		_, _ = w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

// DriveCounts distinguishes metadata checks from recording downloads.
func (s *Server) DriveCounts() (metadata, media int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.driveMetadataCalls, s.driveMediaCalls
}
