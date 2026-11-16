// Video-meeting core: log meetings and participants, link a meeting to a matter,
// and file the meeting transcript and AI summary for matched meetings.
// Provider-neutral: consumes CommEvents only.
import type {
  MeetingInstanceFields,
  MeetingStartedEvent,
  MeetingEndedEvent,
  MeetingParticipantEvent,
  MeetingRecordingReadyEvent,
  EventOutcome,
  CommProvider,
  TranscriptSource,
  SummarySource,
} from "../events";
import * as store from "../store";
import type { PoolClient } from "../store";

const errMsg = (e: unknown) => (e instanceof Error ? e.message : e);

function meetingFields(ev: MeetingInstanceFields, hostStaffId: string | null): store.MeetingFields {
  return {
    providerMeetingId: ev.providerMeetingId,
    providerMeetingInstanceId: ev.providerMeetingInstanceId,
    hostProviderUserId: ev.hostProviderUserId,
    hostStaffId,
    topic: ev.topic,
    meetingType: ev.meetingType,
    scheduledStartAt: ev.scheduledStartAt,
    actualStartAt: ev.actualStartAt,
    actualEndAt: ev.actualEndAt,
    durationMinutes: ev.durationMinutes,
  };
}

async function upsertMeetingFrom(client: PoolClient, ev: MeetingInstanceFields): Promise<string> {
  const hostStaffId = await store.lookupFirmStaffId(client, ev.hostProviderUserId || null);
  const { id } = await store.upsertMeeting(client, meetingFields(ev, hostStaffId));
  return id;
}

// P1-3: resolve and persist the meeting -> matter (and appointment) linkage if not
// already set. Gathers the host email (the host's firm email is rarely the client;
// participant emails carry the client) plus recorded participant emails, runs the
// deterministic meeting matcher (appointment-first, then participant/host email ->
// single contact -> single open matter; any ambiguity -> null -> manual), and
// writes matter_id/appointment_id only when currently null (never clobbers a human
// or prior match). Returns the resolved matter_id (or null).
async function linkMeetingToMatter(client: PoolClient, meetingDbId: string): Promise<string | null> {
  const meeting = await store.getMeetingForLink(client, meetingDbId);
  if (!meeting) return null;
  if (meeting.matterId) return meeting.matterId; // already linked — leave it

  const hostEmail = meeting.hostProviderUserId
    ? await store.lookupProviderUserEmail(client, meeting.hostProviderUserId)
    : null;
  const participantEmails = await store.getParticipantEmails(client, meetingDbId);

  const match = await store.matchMeeting(client, meeting.providerMeetingId, hostEmail, participantEmails);
  if (!match.matterId) return null;

  await store.setMeetingMatter(client, meetingDbId, match.matterId, match.appointmentId);
  return match.matterId;
}

// P1-2: attach the meeting AI summary as a Simone matter note. Idempotent (skip if
// already set / no matter) and best-effort.
async function fileMeetingSummary(client: PoolClient, meetingDbId: string, summary: SummarySource | null): Promise<void> {
  const row = await store.getMeetingSummaryState(client, meetingDbId);
  if (!row || !row.matterId || row.summaryNoteId) return; // unmatched or already attached
  if (!summary) return;
  try {
    const body = await summary.fetch();
    if (!body) return; // no summary yet — best-effort, try again later
    await store.createMeetingSummaryNote(client, meetingDbId, body);
  } catch (e) {
    console.warn(`[comms-core] meeting summary skipped for ${meetingDbId}: ${errMsg(e)}`);
  }
}

// P1-2: file the meeting recording transcript as a document, setting
// transcript_document_id. Best-effort + idempotent. Requires a matched matter
// (internal_number keys the folder).
async function fileMeetingTranscript(
  client: PoolClient,
  provider: CommProvider,
  meetingDbId: string,
  transcript: TranscriptSource | null,
): Promise<void> {
  const row = await store.getMeetingTranscriptState(client, meetingDbId);
  if (!row || !row.matterId || !row.internalNumber || row.transcriptDocumentId) return;
  if (!transcript) return;
  try {
    const t = await transcript.fetch();
    if (!t.available || !t.text) return; // no transcript available
    const clientLabel = row.topic ?? "meeting";
    const docId = await store.fileDocumentBuffer(
      {
        source: provider,
        matterId: row.matterId,
        internalNumber: row.internalNumber,
        docTypeSlug: "meeting_transcript",
        docName: "meeting-transcript",
        clientLabel,
        displayName: `Meeting transcript: ${clientLabel}`.trim(),
      },
      Buffer.from(t.text, "utf8"),
      t.mime === "text/vtt" ? "text/vtt" : "text/plain",
    );
    await store.setMeetingTranscriptDocument(client, meetingDbId, docId);
  } catch (e) {
    console.warn(`[comms-core] meeting transcript skipped for ${meetingDbId}: ${errMsg(e)}`);
  }
}

export async function handleMeeting(client: PoolClient, ev: MeetingStartedEvent | MeetingEndedEvent): Promise<EventOutcome> {
  const instanceId = ev.providerMeetingInstanceId;
  if (!instanceId) return { status: "processed", matterId: null, contactId: null, detail: `${ev.sourceEvent} without uuid` };
  const id = await upsertMeetingFrom(client, ev);
  // Host email rarely matches a client; participants carry the client, so the end
  // event (after participants are recorded) is the more likely resolve, but we try
  // on both — it no-ops once linked.
  const matterId = await linkMeetingToMatter(client, id);
  return { status: "processed", matterId, contactId: null, detail: `${ev.sourceEvent} ${instanceId}` };
}

export async function handleMeetingParticipant(client: PoolClient, ev: MeetingParticipantEvent): Promise<EventOutcome> {
  const instanceId = ev.providerMeetingInstanceId;
  if (!instanceId) return { status: "processed", matterId: null, contactId: null, detail: `${ev.sourceEvent} without uuid` };
  // Ensure the meeting row exists even if the participant event arrives first.
  const meetingRowId = await upsertMeetingFrom(client, ev);

  const email = ev.email;
  const partStaffId = await store.lookupStaffByEmail(client, email);
  const partContactId = partStaffId ? null : await store.lookupContactByEmail(client, email);
  const joined = ev.action === "joined";
  const isHost = ev.providerUserId !== "" && ev.providerUserId === ev.hostProviderUserId;

  const existingId = ev.participantId ? await store.findParticipantId(client, meetingRowId, ev.participantId) : null;

  if (!existingId) {
    await store.insertParticipant(client, {
      meetingDbId: meetingRowId,
      participantId: ev.participantId,
      email,
      displayName: ev.displayName,
      staffId: partStaffId,
      contactId: partContactId,
      joinTime: joined ? ev.joinTime : null,
      leaveTime: joined ? null : ev.leaveTime,
      role: isHost ? "host" : "attendee",
    });
  } else if (joined) {
    await store.updateParticipantJoined(client, existingId, ev.joinTime, email, ev.displayName);
  } else {
    await store.updateParticipantLeft(client, existingId, ev.leaveTime);
  }
  // A participant just joined with a resolvable client email — retry linkage now
  // (this is the event that usually carries the client; it no-ops once linked).
  const matterId = await linkMeetingToMatter(client, meetingRowId);
  return { status: "processed", matterId, contactId: partContactId, detail: `${ev.sourceEvent} ${instanceId}` };
}

export async function handleMeetingRecording(client: PoolClient, ev: MeetingRecordingReadyEvent): Promise<EventOutcome> {
  const instanceId = ev.providerMeetingInstanceId;
  if (!instanceId) return { status: "processed", matterId: null, contactId: null, detail: `${ev.sourceEvent} without uuid` };
  const id = await upsertMeetingFrom(client, ev);
  await store.setMeetingRecordingCompleted(client, id);

  // P1-3: link to a matter (host email + recorded participant emails).
  const matterId = await linkMeetingToMatter(client, id);
  // P1-2: where matched, file the recording transcript and attach the AI summary
  // note. Both best-effort + idempotent.
  await fileMeetingTranscript(client, ev.provider, id, ev.transcript);
  await fileMeetingSummary(client, id, ev.summary);
  return { status: "processed", matterId, contactId: null, detail: `${ev.sourceEvent} ${instanceId}` };
}
