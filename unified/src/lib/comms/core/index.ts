// Communications core entry point. One provider event (one inbox row) becomes a
// CommEvent[] in its adapter; this rolls that batch into one outcome. A batch is
// homogeneous: one provider event never mixes event types.
import type { CommEvent, CallCompletedEvent, EventOutcome } from "../events";
import type { PoolClient } from "../store";
import { handleCalls, handleVoicemail, handleRecording } from "./calls";
import { handleMeeting, handleMeetingParticipant, handleMeetingRecording } from "./meetings";

export async function processCommEvents(
  client: PoolClient,
  events: CommEvent[],
  opts: { backfill?: boolean } = {},
): Promise<EventOutcome> {
  const first = events[0];
  // An empty batch is a call-log event with no call logs: roll up zero calls.
  if (!first || first.type === "call.completed") {
    return handleCalls(client, events as CallCompletedEvent[], opts);
  }
  switch (first.type) {
    case "voicemail.ready":
      return handleVoicemail(client, first);
    case "recording.ready":
      return handleRecording(client, first);
    case "meeting.started":
    case "meeting.ended":
      return handleMeeting(client, first);
    case "meeting.participant":
      return handleMeetingParticipant(client, first);
    case "meeting.recording.ready":
      return handleMeetingRecording(client, first);
  }
}
