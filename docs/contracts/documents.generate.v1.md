# documents.generate.v1

Generate a draft document from one of the firm's templates on a matter. Provided by documents 1.1.0, consumed by
workflows (document steps). One provider per firm. Generation follows the documents module's own rules (its
SPEC.md): tokens resolve through the core with the caller's context token, a run never ships an unresolved token,
output is a new core file with status draft, and Doc Tender names and files it.

## Operations the provider serves

- **list_templates** `{ "query": string|null, "practice_area_id": string|null, "include_packages": bool }`
  returns `{ "templates": [ { "template_id": "...", "name": "...", "kind": "template" | "package",
  "practice_area_ids": ["..."], "needs_input": [ { "token": "...", "label": "...", "type": "text" | "date" |
  "number" | "choice", "choices": ["..."] } ] } ] }`. Archived templates are left out. `needs_input` lists the
  tokens the matter's records can't fill, which the caller must supply.
- **generate** `{ "template_id": "...", "matter_id": "...", "inputs": { "<token>": "<value>" },
  "on_behalf_of_user_id": string|null }` returns `{ "run_id": "...", "files": [ { "file_id": "...",
  "template_id": "...", "arrival_name": "..." } ] }`. A package returns every file or fails whole. With a context
  token the run acts as that viewer; from a service call it acts as the documents module's service principal and
  records `on_behalf_of_user_id` as the author when given. Errors add `missing_input` (with `message` naming each
  missing token's label), `template_archived`, and `matter_closed` when the template refuses closed matters.
- **run_status** `{ "run_id": "..." }` returns `{ "state": "done" | "failed", "files": [...], "error":
  {code, message} | null }`. `generate` is synchronous; this exists so a consumer that lost the response can
  recover it without generating twice (and `request_id` already prevents a second run).

## Events (provider to consumer)

- **document.generated:** `{ "run_id", "matter_id", "template_id", "file_ids": ["..."] }`, sent for every run
  started through this contract, after the files are published.
