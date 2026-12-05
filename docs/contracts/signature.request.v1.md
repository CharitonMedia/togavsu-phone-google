# signature.request.v1

Send any filed document for e-signature and get the signed copy back on the matter. Provided by lawpay-docuseal
1.1.0 through DocuSeal, for any document, not only fee agreements; consumed by mo-estate-planning. One provider
per firm. The provider keeps its batch 1 behavior for fee agreements unchanged.

## Operations the provider serves

- **create** `{ "matter_id": "...", "file_id": "<core file id of the PDF or DOCX to sign>", "title": "...",
  "signers": [ { "role": "client" | "firm" | "other", "contact_id": string|null, "user_id": string|null,
  "order": integer } ], "message": string|null, "notify_client_by_portal": bool }` returns
  `{ "signature_request_id": "...", "status": "sent" }`. A `client` or `other` signer is a core contact with an
  email; a `firm` signer is a core user. Signing order follows `order` (equal numbers sign in parallel). Errors
  add `signer_missing_email`, `file_not_signable` (not a PDF or DOCX, or over the provider's size limit setting),
  `matter_closed`. The provider files nothing until the signed copy exists, except the shared unsigned copy the
  client portal's signature view needs, as its batch 1 send does.
- **status** `{ "signature_request_id": "..." }` returns `{ "status": "sent" | "partially_signed" |
  "completed" | "voided" | "declined", "signers": [ { "role", "contact_id", "user_id", "signed_at":
  string|null } ], "signed_file_id": string|null }`.
- **void** `{ "signature_request_id": "...", "reason": "..." }` returns `{ "status": "voided" }`. Errors add
  `already_completed`.
- **resend** `{ "signature_request_id": "..." }` returns `{ "status": "sent" }`.

## Events (provider to consumer)

- **signature.signer_signed:** `{ "signature_request_id", "matter_id", "file_id", "role", "contact_id",
  "user_id", "signed_at" }`.
- **signature.completed:** `{ "signature_request_id", "matter_id", "file_id", "signed_file_id",
  "completed_at" }`, after the executed PDF is stored as a core file on the matter.
- **signature.voided**, **signature.declined:** `{ "signature_request_id", "matter_id", "file_id", "reason" }`.

Only the consumer that created a request receives its events.
