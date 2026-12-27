package phonegoogle

import "net/http"

// route is one registered handler. Routes under /api/ are JSON calls for agents:
// openapi.json is built from them, so each one needs an OperationID and a Summary.
type route struct {
	Method, Path, Summary string
	handler               http.HandlerFunc
	// OperationID names the call in openapi.json; the core turns it into an MCP tool name.
	OperationID string
	// Admin marks a call only firm admins may make.
	Admin bool
	// Query lists query parameters; Body is the JSON request body schema, if any.
	Query []queryParam
	Body  map[string]any
	// BodyOptional marks a body the caller may leave out.
	BodyOptional bool
	// Idempotent lists the Idempotency-Key header the call passes to the core.
	Idempotent bool
	// Result is the JSON schema of a 200 response.
	Result map[string]any
}

type queryParam struct {
	Name, Description string
	Required          bool
}

func (s *Server) routes() []route {
	return append([]route{
		{Method: http.MethodGet, Path: "/setup", Summary: "Setup tab", handler: s.pageSetup, Admin: true},
		{Method: http.MethodPost, Path: "/setup/subscription", Summary: "Configure Workspace subscription", handler: s.pageSubscription, Admin: true},
		{Method: http.MethodGet, Path: "/health", Summary: "Health tab", handler: s.pageHealth, Admin: true},
		{Method: http.MethodGet, Path: "/api/openapi.json", Summary: "OpenAPI document", handler: s.openapi},
		{Method: http.MethodGet, Path: "/api/setup", Summary: "Google sign-in mode, calendar, and scopes shown on the setup tab", handler: s.apiSetup,
			OperationID: "getSetup", Admin: true, Result: setupSchema},
		{Method: http.MethodGet, Path: "/api/health", Summary: "Voice and Meet capture health shown on the health tab", handler: s.apiHealth,
			OperationID: "getHealth", Admin: true, Result: healthSchema},
		{Method: http.MethodGet, Path: "/api/click-to-call", Summary: "Google Voice click-to-call address for a phone number", handler: s.apiClickToCall,
			OperationID: "getClickToCallURL", Query: []queryParam{{Name: "to", Description: "Phone number in E.164 form, such as +15555550100", Required: true}}, Result: clickToCallSchema},
		{Method: http.MethodPost, Path: "/api/subscription", Summary: "Create or renew the Meet Workspace Events subscriptions", handler: s.apiSubscription,
			OperationID: "createOrRenewSubscription", Admin: true, Result: okSchema},
		{Method: http.MethodPost, Path: "/api/voice/sync", Summary: "Import new Google Voice log events as calls now", handler: s.apiVoiceSync,
			OperationID: "syncVoice", Admin: true, Result: voiceSyncSchema},
		{Method: http.MethodPost, Path: "/api/meetings/ingest", Summary: "Import one Meet conference record by id", handler: s.apiIngestConference,
			OperationID: "ingestMeetConference", Admin: true, Body: ingestSchema, Result: okSchema},
		{Method: http.MethodPost, Path: "/contracts/phone/softphone", Summary: "phone.provider.v1 softphone", handler: s.softphone},
		{Method: http.MethodPost, Path: "/contracts/phone/place_call", Summary: "phone.provider.v1 place_call", handler: s.placeCall},
		{Method: http.MethodPost, Path: "/contracts/phone/staff_mapping", Summary: "phone.provider.v1 staff_mapping", handler: s.phoneStaffMapping},
		{Method: http.MethodPost, Path: "/contracts/phone/artifact", Summary: "phone.provider.v1 artifact", handler: s.phoneArtifact},
		{Method: http.MethodPost, Path: "/contracts/phone/transcript", Summary: "phone.provider.v1 transcript", handler: s.phoneTranscript},
		{Method: http.MethodPost, Path: "/contracts/phone/backfill", Summary: "phone.provider.v1 backfill", handler: s.backfill},
		{Method: http.MethodPost, Path: "/contracts/meetings/create_meeting_link", Summary: "meetings.provider.v1 create_meeting_link", handler: s.createMeetingLink},
		{Method: http.MethodPost, Path: "/contracts/meetings/staff_mapping", Summary: "meetings.provider.v1 staff_mapping", handler: s.meetingsStaffMapping},
		{Method: http.MethodPost, Path: "/contracts/meetings/artifact", Summary: "meetings.provider.v1 artifact", handler: s.meetingsArtifact},
		{Method: http.MethodPost, Path: "/contracts/meetings/transcript", Summary: "meetings.provider.v1 transcript", handler: s.meetingsTranscript},
		{Method: http.MethodPost, Path: "/contracts/meetings/summary", Summary: "meetings.provider.v1 summary", handler: s.meetingsSummary},
	}, s.layoutRoutes()...)
}
