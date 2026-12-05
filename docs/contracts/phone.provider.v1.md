# phone.provider.v1

A phone company's calls and voicemail, fed to the phone module. Ported from Unified's provider-neutral comms
contract (`src/lib/comms/events.ts`): opaque provider ids, pass-through times, and artifacts as fetches so the
phone module never sees a provider token or URL. Many providers may be linked in one firm; each event names its
`provider` (the provider module's id, for example `phone-zoom`).

## Events (provider to phone)

All carry `provider` and `source_event` (the provider's own event name, used only in the outcome detail).

- **call.completed:** `provider_call_id` (upsert key), `provider_call_log_id` (string or null),
  `provider_user_id` (the firm user's id at the provider), `direction` (`inbound`, `outbound`, `internal`),
  `result` (`connected`, `missed`, `voicemail`, `declined`, `busy`, `failed`, `no_answer`, `other`),
  `external_number_raw` (string or null, as the provider sent it), `external_name` (string or null),
  `started_at`, `ended_at` (string or null), `duration_seconds` (integer), `has_voicemail` (boolean),
  `backfilled` (boolean; true for calls sent by a backfill).
- **voicemail.ready:** `provider_call_id`, `provider_call_log_id`, `provider_user_id`, `external_number_raw`,
  `external_name`, `occurred_at`, `duration_seconds`, `audio_ref` (string or null), `transcript_ref` (string or
  null).
- **recording.ready:** `provider_call_id`, `recording_id` (string or null), `audio_ref`, `transcript_ref`.

A `*_ref` is an opaque artifact reference the phone module passes back to `artifact` or `transcript`.

## Operations the provider serves

- **artifact** `{ "ref": "<audio_ref>" }` returns `{ "content_type": "audio/mpeg", "bytes_base64": "..." }`.
  Errors add `expired` (the provider no longer has it) and `too_large` (the response would pass the core's
  modules.contract_call_max_bytes setting; the phone module keeps the call record and shows that in triage). The phone module files the bytes as a core file and never
  keeps them.
- **transcript** `{ "ref": "<transcript_ref>" }` returns `{ "available": bool, "text": string|null,
  "content_type": "text/vtt" or "text/plain", "reason": string|null }`. Not available is a result, not an error.
- **softphone** `{}` returns `{ "embed_url": "...", "allowed_origin": "...", "messages": { "<provider message
  type>": "<phone message type>" } }`, where phone message types are `ready`, `call_started`, `call_ended`,
  `dial`. `unsupported` when the provider has no embeddable softphone.
- **place_call** `{ "provider_user_id": "...", "to_e164": "+15555550123" }` returns `{ "accepted": bool }`.
  `unsupported` when the provider can't place calls this way.
- **staff_mapping** `{}` returns `{ "users": [ { "provider_user_id": "...", "email": "...", "display_name": "..."
  } ] }` so the admin can map provider users to core users.
- **backfill** `{ "from": "<RFC 3339>", "to": "<RFC 3339>" }` returns `{ "queued": integer }`; the provider then
  sends `call.completed` events with `backfilled: true`.

## Outcome

The phone module answers each event delivery with `{ "status": "processed" | "unmatched" |
"pending_disposition" | "failed", "matter_id": string|null, "contact_id": string|null, "detail": "..." }`. The
provider logs it and never retries a `processed` or `unmatched` event.
