# Contributor gaps

No outstanding core gaps on the pinned core revision
`295a6145f766` (core main, 2026-12-07). Tests also pass on core PR 127's head
`7c4c5098bf6f`; this module subscribes to no core events, so PR 127's event scope
rules change nothing for it.

One kit gap is open. A migration may only create, alter or drop tables, indexes and
views, so a migration can't change rows. The one-time resend of lost events needs a row
change, so it runs once from the worker and is recorded in `one_time_work`
(`resend.go`, `TestLostEventsAreSentAgainOnce`).

| Closed item | Core item | Implementation and evidence |
| --- | --- | --- |
| Click-to-call address for Phone | none (phone.provider.v1 contract in togavsu-phone) | `place_call` answers `{"accepted": false, "open_url": ...}` with the Google Voice address that `GET /m/phone-google/api/click-to-call` serves, and makes no Google request. `softphone` still answers `unsupported`. `TestPlaceCallReturnsTheGoogleVoiceAddress`, `TestPlaceCallRefusesAnInvalidNumber`, `TestPlaceCallRepeatsItsAnswerForOneRequestID` and `TestSoftphoneStaysUnsupported` cover it. The copy of the contract in `docs/contracts/` still needs the `open_url` text. |
| Pub/Sub Authorization forwarding | CORE-07 | The declared Workspace hook opts into `forward_authorization` with approved `webhooks:authorization`. `TestCoreHookForwardsAuthorizationAndStoresOnce` sends Google OIDC pushes through the real `/hooks/phone-google/workspace-events` route, rejects invalid identities, and verifies one stored receipt and one set of events on redelivery. Provider-specific Google OIDC verification remains identified in `package/pending.yaml`; the kit HMAC verifier serves a different signature scheme. |
| Recording byte limit | CORE-31 / CORE-36 | Service-principal reads of `modules.contract_call_max_bytes` now succeed. The provider requires that read and compares Drive size metadata plus base64 and envelope overhead before downloading. `TestRecordingLimitThroughRealCore` proves `too_large` without media download through the real broker, `unavailable` without download on read failure, and successful download after recovery. |

Contract events use the documented core 2d targeted envelope with durable UUIDs and
creation timestamps. Its payload is the exact event envelope defined in `docs/contracts/`.
The linked consumer id is the `phone_consumer_id` setting (default `phone`). Timestamped
core events and contract requests are verified with `modulekit.VerifyWebhookHeaders`.
