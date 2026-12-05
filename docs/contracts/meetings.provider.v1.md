# meetings.provider.v1

Meetings from a video provider, fed to the phone module's meeting capture. Same rules and outcome as
phone.provider.v1 (see that file and README.md). Many providers per firm.

## Events (provider to phone)

All carry `provider`, `source_event` and the meeting instance fields: `provider_meeting_id` (string or null),
`provider_meeting_instance_id` (string, `""` when the provider omitted it), `host_provider_user_id`, `topic`
(string or null), `meeting_type` (`instant`, `scheduled`, `recurring`, `other` or null), `scheduled_start_at`,
`actual_start_at`, `actual_end_at` (string or null), `duration_minutes` (integer or null).

- **meeting.started**, **meeting.ended:** the instance fields only.
- **meeting.participant:** adds `action` (`joined`, `left`), `participant_id` (string or null), `email`,
  `display_name`, `join_time`, `leave_time` (string or null), `provider_user_id` (`""` when the participant has no
  provider user).
- **meeting.recording.ready:** adds `recording_refs` (list of `{ "ref": "...", "kind": "audio" | "video" |
  "chat" }`), `transcript_ref` (string or null), `summary_ref` (string or null).

## Operations the provider serves

- **artifact** and **transcript:** as in phone.provider.v1.
- **summary** `{ "ref": "<summary_ref>" }` returns `{ "text": string|null }`; null when none is ready yet.
- **create_meeting_link** `{ "calendar_event_id": "<core id>", "topic": "...", "start": "<RFC 3339>",
  "duration_minutes": integer, "host_provider_user_id": "..." }` returns `{ "join_url": "...",
  "provider_meeting_id": "..." }`. The join URL is the only URL any contract returns, because staff and guests
  need it to join; the phone module writes it on the core calendar event and nowhere else.
- **staff_mapping:** as in phone.provider.v1.
