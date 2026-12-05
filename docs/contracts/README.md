# Batch 2 module service contracts

These are the four named contracts that batch 2 modules provide or consume through the core's contract proxy
(CORE-31 in docs/modules/CORE-CHANGES-2.md of the core repository). Each file is the whole contract: provider and
consumer build to it exactly, and neither adds fields the other must understand. A lane never edits this folder;
propose a change in the PR body under "Proposed change".

Rules shared by every contract:

- **Transport.** A consumer calls `POST /api/v1/modules/contracts/{contract}/{operation}` on the core with a JSON
  body. The core forwards it to the provider's declared path for that operation, signed with the core's event HMAC
  scheme, carrying the caller's context token when there is one. A provider pushes a contract event through the
  core the same way core events are delivered, and the consumer's events endpoint receives it.
- **Envelope.** Every request body is `{"request_id": "<uuid>", "input": {...}}`. `request_id` is the consumer's
  idempotency key: the provider returns the same result for the same `request_id` for at least 7 days and never
  repeats a side effect. Every response body is either `{"ok": true, "result": {...}}` or
  `{"ok": false, "error": {"code": "<code>", "message": "<plain words for staff>"}}` with HTTP 200 for both, so
  the core proxy can pass it through unchanged. Transport failures are the core's own errors.
- **Shared error codes.** `invalid_input`, `not_found`, `not_allowed` (the context token's viewer may not do this),
  `unavailable` (the provider can't reach its outside service; safe to retry), `unsupported` (the provider doesn't
  do this operation). A contract may add codes; it lists them.
- **Events.** Every contract event is `{"contract": "<name>", "event": "<type>", "event_id": "<uuid>",
  "occurred_at": "<RFC 3339>", "data": {...}}`. `event_id` is unique; consumers dedupe on it permanently.
- **Ids and times.** Core ids are the core's UUIDs as strings. Provider ids are opaque strings the consumer stores
  and never parses. Provider times are passed through as the provider gave them (ISO 8601 strings), and core-made
  times are RFC 3339 UTC.
- **No secrets.** No request, response or event carries a password, token, API key, signed URL or provider
  credential. Bytes move only as core files or through a contract fetch operation.
- **Versioning.** A breaking change is a new name (`.v2`). Adding an optional field is not breaking; consumers
  ignore fields they don't know.
- **Test fixture.** Each module tests every contract it uses against a signed test fixture module built in its
  own test code from this folder; the fixture never ships.

| Contract | Provider | Consumers | Cardinality |
| --- | --- | --- | --- |
| phone.provider.v1 | phone-zoom, phone-google | phone | many providers per firm |
| meetings.provider.v1 | phone-zoom, phone-google | phone | many providers per firm |
| documents.generate.v1 | documents 1.1.0 | workflows | one provider per firm |
| signature.request.v1 | lawpay-docuseal 1.1.0 | mo-estate-planning | one provider per firm |
