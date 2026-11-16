// Zoom adapter: a Zoom webhook event in, provider-neutral CommEvents out. All
// knowledge of Zoom payload field names, result strings, meeting type codes and
// API fetchers lives here; core/ never sees them.
//
// payload_json is the FULL Zoom event: { event, payload: { object, account_id }, event_ts }.
// Server-only.
import type {
  CommEvent,
  CallDirection,
  CallResult,
  ArtifactSource,
  TranscriptSource,
  SummarySource,
  MeetingInstanceFields,
} from "../events";
import { mapZoomResult } from "@/lib/zoom/result-map";
import { downloadZoomArtifact } from "@/lib/zoom/filing";
import {
  getVoicemailDetail,
  getRecordingTranscript,
  getMeetingSummary,
  getMeetingTranscript,
} from "@/lib/zoom/client";
import { composeMeetingSummaryBody } from "@/lib/zoom/summary-note";

type Obj = Record<string, unknown>;

/** Zoom events the adapter maps; every other event is ignored (returns []). */
export const ZOOM_MAPPED_EVENTS: ReadonlySet<string> = new Set([
  "phone.callee_call_log_completed",
  "phone.caller_call_log_completed",
  "phone.voicemail_received",
  "phone.recording_completed",
  // No phone.recording_transcript_completed event exists (live-verified
  // 2026-06-15 #4); phone-call transcripts are pulled via API on recording.
  "meeting.started",
  "meeting.ended",
  "meeting.participant_joined",
  "meeting.participant_left",
  "recording.completed", // cloud recording, distinct from phone.recording_completed
]);

function mapMeetingType(t: unknown): MeetingInstanceFields["meetingType"] {
  if (t == null) return null;
  const n = Number(t);
  if (n === 1) return "instant";
  if (n === 2) return "scheduled";
  if (n === 3 || n === 8) return "recurring";
  return "other";
}

function audioSource(downloadUrl: string | undefined, label: string): ArtifactSource | null {
  if (!downloadUrl) return null;
  return { fetch: () => downloadZoomArtifact(downloadUrl, label, "audio/mpeg") };
}

// Voicemail transcript: not on the webhook payload (recon 2026-06-19); it lives on
// the per-voicemail detail (GET /phone/voice_mails/{id} -> transcription.content,
// status 2 = ready, 999 = none/failed). A fetch failure throws (core flags it).
function voicemailTranscriptSource(voicemailId: string | null): TranscriptSource | null {
  if (!voicemailId) return null;
  return {
    fetch: async () => {
      const detail = await getVoicemailDetail(voicemailId);
      const content = detail.transcription?.content;
      const status = detail.transcription?.status;
      if (status === 2 && typeof content === "string" && content.trim()) {
        return { available: true, text: content, mime: "text/plain", reason: null };
      }
      return { available: false, text: null, mime: "text/plain", reason: `voicemail transcription status=${status ?? "absent"}` };
    },
  };
}

// Phone recording transcript. getRecordingTranscript never throws on HTTP/12001
// "transcription disabled"/parse errors (returns available:false); only a token
// failure throws.
function recordingTranscriptSource(recordingId: string | null): TranscriptSource | null {
  if (!recordingId) return null;
  return { fetch: () => getRecordingTranscript(recordingId) };
}

function meetingInstance(obj: Obj, ended: boolean): MeetingInstanceFields {
  return {
    providerMeetingId: obj.id != null ? String(obj.id) : null,
    providerMeetingInstanceId: String(obj.uuid ?? ""),
    hostProviderUserId: String(obj.host_id ?? ""),
    topic: (obj.topic as string) ?? null,
    meetingType: mapMeetingType(obj.type),
    scheduledStartAt: (obj.start_time as string) ?? null,
    actualStartAt: !ended ? ((obj.start_time as string) ?? null) : null,
    actualEndAt: ended ? ((obj.end_time as string) ?? null) : null,
    durationMinutes: ended && obj.duration != null ? Number(obj.duration) : null,
  };
}

export function zoomToCommEvents(
  event: string,
  fullPayload: Obj,
  // Reserved for adapter options; the backfill flag is a core concern and is
  // passed to core directly.
  _opts: { backfill?: boolean } = {}, // eslint-disable-line @typescript-eslint/no-unused-vars
): CommEvent[] {
  const obj = ((fullPayload?.payload as Obj)?.object ?? {}) as Obj;
  const base = { provider: "zoom" as const, sourceEvent: event };

  switch (event) {
    case "phone.callee_call_log_completed":
    case "phone.caller_call_log_completed": {
      const firmUserId = String(obj.user_id ?? "");
      const logs = (Array.isArray(obj.call_logs) ? obj.call_logs : []) as Obj[];
      return logs.map((raw) => {
        const direction = (["inbound", "outbound", "internal"].includes(String(raw.direction))
          ? String(raw.direction)
          : "inbound") as CallDirection;
        const outbound = direction === "outbound";
        return {
          ...base,
          type: "call.completed",
          providerCallId: String(raw.call_id),
          providerCallLogId: String(raw.id ?? raw.call_log_id ?? "") || null,
          providerUserId: firmUserId,
          direction,
          result: mapZoomResult(String(raw.result ?? "")) as CallResult,
          externalNumberRaw: ((outbound ? raw.callee_number : raw.caller_number) as string) ?? null,
          externalName: String((outbound ? raw.callee_name : raw.caller_name) ?? "") || null,
          startedAt: (raw.date_time as string) ?? null,
          endedAt: (raw.call_end_time as string) ?? null,
          durationSeconds: Number(raw.duration ?? 0) || 0,
          hasVoicemail: raw.has_voicemail === true,
        };
      });
    }

    case "phone.voicemail_received":
      return [
        {
          ...base,
          type: "voicemail.ready",
          providerCallId: String(obj.call_id),
          providerCallLogId: String(obj.call_log_id ?? "") || null,
          providerUserId: String(obj.callee_user_id ?? (obj.owner as Obj)?.id ?? ""),
          externalNumberRaw: (obj.caller_number as string) ?? null,
          externalName: String(obj.caller_name ?? "") || null,
          occurredAt: (obj.date_time as string) ?? null,
          durationSeconds: Number(obj.duration ?? 0) || 0,
          audio: audioSource(obj.download_url as string | undefined, "voicemail"),
          transcript: voicemailTranscriptSource(String(obj.id ?? obj.voicemail_id ?? "") || null),
        },
      ];

    case "phone.recording_completed": {
      // Defensive: recordings[0] when present, else the object itself.
      const recObj = (obj.recordings as Obj[] | undefined)?.[0] ?? obj;
      const recordingId = String(recObj.id ?? obj.recording_id ?? "") || null;
      return [
        {
          ...base,
          type: "recording.ready",
          providerCallId: String(obj.call_id ?? recObj.call_id ?? ""),
          recordingId,
          audio: audioSource((recObj.download_url ?? recObj.file_url) as string | undefined, "call_recording"),
          transcript: recordingTranscriptSource(recordingId),
        },
      ];
    }

    case "meeting.started":
    case "meeting.ended":
      return [{ ...base, ...meetingInstance(obj, event === "meeting.ended"), type: event }];

    case "meeting.participant_joined":
    case "meeting.participant_left": {
      const p = (obj.participant ?? {}) as Obj;
      return [
        {
          ...base,
          ...meetingInstance(obj, false),
          type: "meeting.participant",
          action: event === "meeting.participant_joined" ? "joined" : "left",
          participantId: String(p.participant_uuid ?? p.id ?? p.user_id ?? "") || null,
          email: (p.email as string) || null,
          displayName: (p.user_name as string) ?? null,
          joinTime: (p.join_time as string) ?? null,
          leaveTime: (p.leave_time as string) ?? null,
          providerUserId: String(p.user_id ?? ""),
        },
      ];
    }

    case "recording.completed": {
      const uuid = String(obj.uuid ?? "");
      const summary: SummarySource = {
        fetch: async () => {
          const res = await getMeetingSummary(uuid);
          if (!res.available || !res.detail) return null;
          return composeMeetingSummaryBody(res.detail) || null;
        },
      };
      return [
        {
          ...base,
          ...meetingInstance(obj, false),
          type: "meeting.recording.ready",
          // Cloud-recording transcript (dormant: 0 cloud recordings today).
          transcript: { fetch: () => getMeetingTranscript(uuid) },
          summary,
        },
      ];
    }

    default:
      return [];
  }
}
