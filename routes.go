package phonegoogle

import "net/http"

type route struct {
	Method, Path, Summary string
	handler               http.HandlerFunc
}

func (s *Server) routes() []route {
	return []route{
		{http.MethodGet, "/setup", "Setup tab", s.pageSetup},
		{http.MethodPost, "/setup/subscription", "Configure Workspace subscription", s.apiSubscription},
		{http.MethodGet, "/health", "Health tab", s.pageHealth},
		{http.MethodGet, "/api/openapi.json", "OpenAPI document", s.openapi},
		{http.MethodGet, "/api/health", "Health JSON", s.apiHealth},
		{http.MethodGet, "/api/click-to-call", "Click-to-call URL", s.apiClickToCall},
		{http.MethodPost, "/api/subscription", "Create or renew Workspace Events subscription", s.apiSubscription},
		{http.MethodPost, "/api/voice/sync", "Import Voice log events", s.apiVoiceSync},
		{http.MethodPost, "/api/meetings/ingest", "Ingest a Meet conference record", s.apiIngestConference},
		{http.MethodPost, "/contracts/phone/softphone", "phone.provider.v1 softphone", s.softphone},
		{http.MethodPost, "/contracts/phone/place_call", "phone.provider.v1 place_call", s.placeCall},
		{http.MethodPost, "/contracts/phone/staff_mapping", "phone.provider.v1 staff_mapping", s.phoneStaffMapping},
		{http.MethodPost, "/contracts/phone/artifact", "phone.provider.v1 artifact", s.phoneArtifact},
		{http.MethodPost, "/contracts/phone/transcript", "phone.provider.v1 transcript", s.phoneTranscript},
		{http.MethodPost, "/contracts/phone/backfill", "phone.provider.v1 backfill", s.backfill},
		{http.MethodPost, "/contracts/meetings/create_meeting_link", "meetings.provider.v1 create_meeting_link", s.createMeetingLink},
		{http.MethodPost, "/contracts/meetings/staff_mapping", "meetings.provider.v1 staff_mapping", s.meetingsStaffMapping},
		{http.MethodPost, "/contracts/meetings/artifact", "meetings.provider.v1 artifact", s.meetingsArtifact},
		{http.MethodPost, "/contracts/meetings/transcript", "meetings.provider.v1 transcript", s.meetingsTranscript},
		{http.MethodPost, "/contracts/meetings/summary", "meetings.provider.v1 summary", s.meetingsSummary},
	}
}
