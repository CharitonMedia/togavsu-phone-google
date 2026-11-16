// Phone-call core: match the external number to a contact/matter, set the triage
// disposition, reconcile click-to-call intents, and file voicemail/recording audio
// and transcripts for matched calls. Provider-neutral: consumes CommEvents only.
//
// Idempotency: calls are keyed by provider call id with find-or-create (the single
// worker serializes processing, so no race). Re-delivering the same call id
// enriches the existing row instead of duplicating it. The call-completed and
// voicemail events for one call share a call id and merge into one row (lazy
// enrichment); they can arrive in either order.
import type {
  CallCompletedEvent,
  VoicemailReadyEvent,
  RecordingReadyEvent,
  EventOutcome,
} from "../events";
import * as store from "../store";
import type { MatchResult, PoolClient } from "../store";

const errMsg = (e: unknown) => (e instanceof Error ? e.message : e);

export function rollup(parts: { match: MatchResult; triage: boolean }[]): EventOutcome {
  const matched = parts.find((p) => p.match.matterId) ?? null;
  const contact = parts.find((p) => p.match.contactId) ?? null;
  const anyTriage = parts.some((p) => p.triage);
  const status: EventOutcome["status"] = anyTriage
    ? "pending_disposition"
    : matched
      ? "processed"
      : "unmatched";
  return {
    status,
    matterId: matched?.match.matterId ?? null,
    contactId: contact?.match.contactId ?? null,
    detail: `${parts.length} call(s); matched_matter=${Boolean(matched)}; triage=${anyTriage}`,
  };
}

export async function handleCalls(
  client: PoolClient,
  events: CallCompletedEvent[],
  opts: { backfill?: boolean } = {},
): Promise<EventOutcome> {
  const parts: { match: MatchResult; triage: boolean }[] = [];

  for (const ev of events) {
    const firmStaffId = await store.lookupFirmStaffId(client, ev.providerUserId);
    const result = ev.hasVoicemail ? "voicemail" : ev.result;
    const externalE164 = store.normalizeToE164(ev.externalNumberRaw);
    const match = await store.matchExternalNumber(externalE164);
    // P1-3: an inbound number classified auto_dismiss never enters triage; the call
    // still logs (disposition 'dismissed', auto-handled) so the list stays clean.
    const autoDismiss = await store.lookupAutoDismiss(client, externalE164);
    const triage = !autoDismiss && store.needsTriage(ev.direction, result);

    const { id: callDbId } = await store.upsertCall(client, {
      providerCallId: ev.providerCallId,
      providerCallLogId: ev.providerCallLogId,
      providerUserId: ev.providerUserId,
      firmStaffId,
      direction: ev.direction,
      result,
      externalE164,
      externalNameRaw: ev.externalName,
      startedAt: ev.startedAt,
      endedAt: ev.endedAt,
      durationSeconds: ev.durationSeconds,
      match,
      // auto_dismiss -> 'dismissed'; backfilled historical calls -> 'auto' (matter
      // call-history, not live triage) so a 2-week import does not flood triage.
      disposition: autoDismiss ? "dismissed" : triage && !opts.backfill ? "pending" : "auto",
    });

    // Reconcile outbound PMS-initiated calls back to their click-to-call intent.
    // Skipped for backfill: a historical call must not grab a freshly-created
    // live intent (reconciliation matches intents within 6h of processing time).
    if (ev.direction === "outbound" && externalE164 && !opts.backfill) {
      await store.reconcileOutboundIntent(client, callDbId, ev.providerCallId, externalE164, ev.providerUserId);
    }

    parts.push({ match, triage });
  }
  return rollup(parts);
}

export async function handleVoicemail(client: PoolClient, ev: VoicemailReadyEvent): Promise<EventOutcome> {
  const firmStaffId = await store.lookupFirmStaffId(client, ev.providerUserId);
  const externalE164 = store.normalizeToE164(ev.externalNumberRaw);
  const match = await store.matchExternalNumber(externalE164);
  const autoDismiss = await store.lookupAutoDismiss(client, externalE164);

  const { id: callId } = await store.upsertCall(client, {
    providerCallId: ev.providerCallId,
    providerCallLogId: ev.providerCallLogId,
    providerUserId: ev.providerUserId,
    firmStaffId,
    direction: "inbound",
    result: "voicemail",
    externalE164,
    externalNameRaw: ev.externalName,
    startedAt: ev.occurredAt,
    endedAt: null,
    durationSeconds: ev.durationSeconds,
    match,
    disposition: autoDismiss ? "dismissed" : "pending",
  });

  // P0-2: file the voicemail AUDIO + TRANSCRIPT for a matched voicemail. Everything
  // is best-effort and idempotent: the call record is load-bearing, so a download
  // or fetch failure is logged, never fatal, and a missing transcript flags
  // transcript-pending (audio still files).
  const occurredAt = ev.occurredAt ? new Date(ev.occurredAt) : undefined;
  const clientLabel = ev.externalName ?? externalE164 ?? "caller";
  const dateLabel = ev.occurredAt?.slice(0, 10) ?? "";

  if (match.matterId && match.internalNumber) {
    // (1) Voicemail audio. Skip if already filed.
    if (ev.audio) {
      if (!(await store.getVoicemailDocumentId(client, callId))) {
        try {
          const { buf, mime } = await ev.audio.fetch();
          const docId = await store.fileDocumentBuffer(
            {
              source: ev.provider,
              matterId: match.matterId,
              internalNumber: match.internalNumber,
              docTypeSlug: "voicemail",
              docName: "voicemail",
              clientLabel,
              displayName: `Voicemail ${dateLabel} from ${clientLabel}`.trim(),
              occurredAt,
            },
            buf,
            mime,
          );
          await store.setVoicemailDocument(client, callId, docId);
        } catch (e) {
          console.warn(`[comms-core] voicemail audio filing skipped for call ${callId}: ${errMsg(e)}`);
        }
      }
    }

    // (2) Voicemail transcript: file it as a voicemail_transcript document, set
    // transcript_document_id, and populate the voicemail_transcript text column.
    // Skip if a transcript is already filed.
    if (!(await store.getCallTranscriptDocumentId(client, callId)) && ev.transcript) {
      try {
        const t = await ev.transcript.fetch();
        if (t.available && t.text) {
          const docId = await store.fileDocumentBuffer(
            {
              source: ev.provider,
              matterId: match.matterId,
              internalNumber: match.internalNumber,
              docTypeSlug: "voicemail_transcript",
              docName: "voicemail-transcript",
              clientLabel,
              displayName: `Voicemail transcript ${dateLabel} from ${clientLabel}`.trim(),
              occurredAt,
            },
            Buffer.from(t.text, "utf8"),
            "text/plain",
          );
          await store.setVoicemailTranscript(client, callId, docId, t.text.trim());
          await store.clearTranscriptPending(client, callId);
        } else {
          // No transcript yet -> audio is filed, transcript awaited.
          await store.flagTranscriptPending(client, callId, t.reason ?? "voicemail transcript unavailable");
        }
      } catch (e) {
        // Detail fetch failed (network/expired) -> best-effort, flag and move on.
        await store.flagTranscriptPending(client, callId, `voicemail detail fetch failed: ${errMsg(e)}`);
        console.warn(`[comms-core] voicemail transcript skipped for call ${callId}: ${errMsg(e)}`);
      }
    }
  }
  return rollup([{ match, triage: !autoDismiss }]);
}

export async function handleRecording(client: PoolClient, ev: RecordingReadyEvent): Promise<EventOutcome> {
  const call = await store.findCallForRecording(client, ev.providerCallId);
  if (!call) return { status: "unmatched", matterId: null, contactId: null, detail: "recording for unknown call_id" };
  await store.setRecordingId(client, call.id, ev.recordingId);
  const clientLabel = call.externalNameRaw ?? call.externalE164 ?? "caller";
  if (ev.audio && call.matterId && call.internalNumber && !call.recordingDocumentId) {
    try {
      const { buf, mime } = await ev.audio.fetch();
      const docId = await store.fileDocumentBuffer(
        {
          source: ev.provider,
          matterId: call.matterId,
          internalNumber: call.internalNumber,
          docTypeSlug: "call_recording",
          docName: "call-recording",
          clientLabel,
          displayName: `Call recording from ${clientLabel}`,
        },
        buf,
        mime,
      );
      await store.setRecordingDocument(client, call.id, docId);
    } catch (e) {
      console.warn(`[comms-core] recording filing skipped for call ${call.id}: ${errMsg(e)}`);
    }
  }

  // P0-1: fetch + file the recording transcript after the audio. Best-effort and
  // idempotent (skip if transcript_document_id already set). An unavailable
  // transcript flags the call transcript-pending so a retry files it later. The
  // filed document (transcript_document_id) is the system of record for the
  // recording transcript text (no dedicated column).
  if (call.matterId && call.internalNumber && !call.transcriptDocumentId) {
    if (!ev.recordingId || !ev.transcript) {
      await store.flagTranscriptPending(client, call.id, "recording transcript: no recording id on event");
    } else {
      try {
        const t = await ev.transcript.fetch();
        if (t.available && t.text) {
          const mime = t.mime === "text/vtt" ? "text/vtt" : "text/plain";
          const docId = await store.fileDocumentBuffer(
            {
              source: ev.provider,
              matterId: call.matterId,
              internalNumber: call.internalNumber,
              docTypeSlug: "call_transcript",
              docName: "call-transcript",
              clientLabel,
              displayName: `Call transcript from ${clientLabel}`,
            },
            Buffer.from(t.text, "utf8"),
            mime,
          );
          await store.setCallTranscriptDocument(client, call.id, docId);
          await store.clearTranscriptPending(client, call.id);
        } else {
          await store.flagTranscriptPending(client, call.id, `recording transcript unavailable: ${t.reason ?? "unknown"}`);
        }
      } catch (e) {
        // Only an infrastructure failure reaches here (sources swallow HTTP and
        // availability errors). Still best-effort: flag, never lose the call.
        await store.flagTranscriptPending(client, call.id, `recording transcript fetch error: ${errMsg(e)}`);
        console.warn(`[comms-core] recording transcript skipped for call ${call.id}: ${errMsg(e)}`);
      }
    }
  }
  return { status: call.matterId ? "processed" : "unmatched", matterId: call.matterId, contactId: null, detail: "recording filed" };
}
