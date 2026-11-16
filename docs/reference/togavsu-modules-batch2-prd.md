# Togavsu modules PRD, batch 2

Approved scope for the second batch of Togavsu marketplace modules, plus one core section for migration import. Every decision below is final for this build. Where Patrick hasn't ruled, the PRD states a default and the reason for it.

## 1. What we're building

Nine signed marketplace modules, one core update that gives them the API they need, one core migration feature, and paid listings in the marketplace.

- **Intake (intake):** phone intake, a public intake flow, and questionnaires with uploads, built on a form editor. It ships with one general firm intake questionnaire.
- **Discovery (discovery):** requests received and the client answer flow, firm review, the objection library, privilege claims, answers received with their analysis, exhibits, productions and the response documents.
- **Phone and meetings (phone):** the provider-neutral call log, triage, click-to-call, the softphone panel and meeting capture. It does nothing alone; a provider module feeds it.
- **Zoom (phone-zoom):** the Zoom Phone and Zoom Meetings provider for the phone module.
- **Google Voice and Meet (phone-google):** the Google provider for the phone module.
- **Workflows (workflows):** per-practice-area workflow templates, firm tasks, and triggers that create tasks, deadlines, calendar events, documents and messages.
- **Google account banner and NotebookLM (google-notebooklm):** the firm-account banner on staff pages and the matter NotebookLM panel.
- **Matter wiki (matter-wiki):** a per-matter wiki built from Doc Tender's Markdown copies, with every fact tied to its source page.
- **Missouri estate planning (mo-estate-planning):** the Missouri estate planning template system with its intake questionnaires. Paid, $150 a month per firm.

Core work:

- **Module API update 2 (section 4):** service calls for the records these modules write in the background, module service contracts, the forms kit, the banner slot, public module pages and fixes for the open contributor gaps.
- **Migration import: opening invoices (section 6):** a core feature, not a module, because a firm can't move onto Togavsu without bringing its open balances.
- **Paid listings (section 17):** price from the manifest, the upload taking the signed file, and a subscription and license flow any author can use.

On Nov 16, 2026 Patrick picked this list. His words on intake: "probably don't include veterans evals - or my specific intake questionnaires. Perhaps generate a general firm intake questionaire." On phone and meetings he asked whether it could be built provider neutral with Zoom and Google modules, and said yes to that shape. On opening invoices: "It seem like a core requirement not a module. Wouldn't that be required to transition to the app?" and said yes to it going into core migration import. On estate planning: "that one will have a fee. $150 a month (fee subject to change as we analyze it) and include the intake questionnaires for estate planning."

The consult design sheet isn't in this batch. Patrick: "we need to tweak it some first." Record importers for MyCase and Clio and a self-hosted mail server stay later modules.

Each module is built from Nolan PMS Unified's working approach, written clean on Togavsu's records. Built fresh means writing it clean; it doesn't mean throwing out a working idea. Where Unified had a known bug, the module is built with the fix, and the section says which.

## 2. Fixed decisions

- **Order.** Batch 1's module API update (CORE-01 to CORE-29) lands first. Then module API update 2 (CORE-30 onward) and the opening invoice import ship as one signed core update. The marketplace paid-listing work builds beside it. Then the nine modules build in parallel. Section 18 has the order.
- **Marketplace modules, not core.** Each module is its own signed package and container image under every rule in core PRD sections 9 and 9.9. The core installs and runs with none of them.
- **One repo per module.** Each module lives in its own repo, CharitonMedia/togavsu-{id}: togavsu-intake, togavsu-discovery, togavsu-phone, togavsu-phone-zoom, togavsu-phone-google, togavsu-workflows, togavsu-google-notebooklm, togavsu-matter-wiki and togavsu-mo-estate-planning. Images publish to ghcr.io/charitonmedia/togavsu-{id}. Each repo copies the layout and CI of the batch 1 module repos.
- **Public kit only.** Every module is built only from the public kit (pkg/modulekit, cmd/togavsu-module, pkg/modulekit/coretest), the public API and the docs, the same way an outside author would build one. This batch tests the module system for future contributors as much as it ships features. A gap a module hits goes into docs/modules/CONTRIBUTOR-GAPS.md and gets fixed in the core, never worked around inside the module.
- **Author and version.** Author Chariton Media for all nine. Each starts at 1.0.0.
- **Price and license.** Eight modules are free under "Same as Togavsu", the core's source-available license. mo-estate-planning is $150 a month per firm under a Chariton Media commercial license, and its repo is private. The price is a listing value the author can change (section 17), because Patrick said the fee is subject to change.
- **Self-contained.** No module reads core tables. Each has its own schema, mod_{id} with hyphens as underscores, links to core records by id with ON DELETE RESTRICT, and copies no core record. Every file is a core file record. Modules reach each other only through core-brokered service contracts (CORE-31), never by calling another module's address.
- **Access comes from the core.** Walls, roles and attorney-only rules are decided in the core's service layer for every module call. A service call runs as the module's service principal, which sits outside every wall: a walled matter's records are left out of its lists and not_found on its gets.
- **No restarts.** Installing, configuring, updating, disabling and removing a module never restarts the core.
- **Endpoints for agents.** Every action on a module screen is also a JSON endpoint under /m/{id}/api/, authenticated by a context token from POST /api/v1/modules/{id}/context-tokens. Each module serves /m/{id}/api/openapi.json and lists its endpoints in its help guide.
- **Every tunable is a setting.** Any value a firm might change is a module setting, checked by settings.CheckModule. Limits an outside service fixes stay constants.
- **Credentials at runtime only.** Zoom, Google, NotebookLM connector, Stripe and AI keys are entered by the firm admin, or for the marketplace by its operator, at runtime. Secrets sit in the core's sealed secret store or as secret settings, never in a module table, log or response. The build creates no service credential and never uses client data.
- **Outside services are faked in every test.** No test, CI job or default setting reaches Zoom, Google, NotebookLM, Stripe or an AI provider.
- **AI goes through the core.** Every model call is a createAiCall with a task the manifest declares in ai_tasks. The module never holds a provider key, and the core's router, wall check and call log apply.
- **Time.** Every stored time is timestamptz. Provider timestamps pass through as ISO strings. Date-only values stay dates. "Today" is computed in the firm's time zone. Unified's naive-timestamp bug is the reason.
- **Release stays private.** Images and packages stay private, and no listing goes public, until Patrick says so. The build tests against a local marketplace.

## 3. Sources and precedence

- **This PRD.** It wins over every other source on what it states.
- **Core PRD** (togavsu-core-prd.md) and docs/modules/CORE-CHANGES.md, MODULE-KIT.md and CONTRIBUTOR-GAPS.md on main.
- **Batch 1 PRD** (togavsu-initial-modules-prd.md) for every shared rule this PRD doesn't restate.
- **Unified's working code** on Render-1 at /mnt/claude-workspace/nolan-pms/nolan-pms-unified, for each module's behavior:
  - intake: src/questionnaire, the phone intake routes and the public intake flow
  - discovery: src/lib/discovery, PRD-rogs-rfp-discovery.md and PRD-discovery-doc-handling.md
  - phone: src/lib/comms (the comms event contract, live since Oct 7, 2026) and src/lib/zoom
  - google-notebooklm: GoogleAccountBanner.tsx, /api/staff-google-account and the matter notebook panel
  - workflows: the workflows placeholder page
- **DocForge** at /mnt/claude-workspace/wealthcounsel-replacement for the estate planning engine, templates and clause library.
- **Patrick's recorded decisions** on the matter wiki, the RogsRFP orchestrator pattern and DocForge.

Criterion ids: CU2 for the core update, IMP for opening invoices, MKT for paid listings, and per module MOD-ITK, MOD-DSC, MOD-PHN, MOD-ZOM, MOD-GOO, MOD-WFL, MOD-NBL, MOD-WIK and MOD-EST. Shared and cross-module criteria are B2-ALL and B2-INT.

## 4. Core update: module API update 2

### 4.1 Rules

Module API update 2 is one core update, built by one module-core lane on top of batch 1's update, released as a signed core image and applied overnight by the supervisor. Every rule in batch 1 PRD section 4.1 holds: walls in the service layer, the append-only trust ledger, audit of every write and service call, API and MCP parity, settings in the registry, expand-only migrations, and old modules that keep working unchanged. Every addition is part of the public module API, documented in docs/api/modules.md and the OpenAPI spec, and open to any signed module that requests the scope and gets the admin's approval. Nothing in the core checks a module's id or author.

### 4.2 Additions

| Item | What the core adds | Needed by |
|---|---|---|
| CORE-30 Wider service calls | Marks these operations delegated_viewer_or_service_principal, each with its own per-minute limit setting: createContact, contact emails and phones, getContact, listContacts by email or phone (exact match only), createMatter, createMatterParty, getMatter, listMatters, runConflictCheck, getConflictCheck, createCalendarEvent, updateCalendarEvent, deleteCalendarEvent, listCalendarEvents, previewAvailableDates, createDeadline, updateDeadline, createNote, listMatterTimeline, listFileRenditions and downloadFileRendition for the markdown kind. A service-principal write records the module as its author and source service. | intake, phone, workflows, matter-wiki, discovery |
| CORE-31 Module service contracts | Manifest fields provides and consumes, each a list of named, versioned contracts such as phone.provider.v1. The admin approves each link between a consumer and a provider on the Modules tab. The core proxies the call: POST /api/v1/modules/contracts/{contract}/{operation} from the consumer reaches the provider's declared path, signed by the core with the same HMAC scheme as events, carrying the caller's context token when there is one. Providers can also push contract events to a consumer, delivered like core events. One provider per contract per firm unless the contract says many. No module learns another module's address. | phone, phone-zoom, phone-google, workflows, mo-estate-planning, documents 1.1, lawpay-docuseal 1.1 |
| CORE-32 Public module pages | Manifest public_pages: paths served at /p/{id}/... with no sign-in, under a per-IP rate limit setting, a body size limit setting and the core's CSRF and HMAC step-token helpers. A public page's server calls run as the module's service principal and only on operations the manifest lists under public_operations. The admin sees the public pages and their operations at install. | intake |
| CORE-33 Forms kit | A public kit package, pkg/modulekit/forms: the form definition model (tracks, screens, fields), the 16 field types (text, email, tel, textarea, number, date, select, multi-select, boolean, radio, address, masked, read-only, hidden, file, repeating), the conditions (eq, neq, in, exists, notExists, gt, lt, gte, lte, and count conditions on repeating groups), validation, an HTMX renderer for staff, client and public pages, autosave endpoints with offline queue, "I don't know" answers, and masked-field encryption through the module secret store. Answers stay in the calling module's own schema. | intake, mo-estate-planning |
| CORE-34 Banner slot | Manifest staff_banner: the core reserves a slot above every staff page and loads the module's banner page there in a sandboxed same-origin frame of fixed height. The frame bridge reports show or hide. One banner per module; the admin orders them. | google-notebooklm |
| CORE-35 Manifest price | The manifest's price field takes either the old string or a structured value {amount_cents, currency, interval: month or year, note}. The core shows it on the install screen and stores it; the core never charges, checks or enforces a price. | mo-estate-planning, marketplace |
| CORE-36 Contributor gap fixes | Fixes every open row in CONTRIBUTOR-GAPS.md that this batch hits: the /m/ proxy forwards X-Togavsu-Context-Token; /api/v1/me accepts a context token; a missing scope answers scope_denied, not a bare 403; the webhook signature format matches the docs; POST /api/v1/notes writes core.notes; invoices, payments and expenses are stored as rows in core.invoices, core.payments and core.expenses so module foreign keys work; conflict decisions emit conflict_check.decided as the contract says; getConflictCheck and createEvent are open to service calls; Accepts() reports core_items so a module can see which core items are built; coretest gains stand-ins for mail and Doc Tender renditions. Each fix closes its row in CONTRIBUTOR-GAPS.md. | all nine |
| CORE-37 Opening invoice import | Section 6. | core |

### 4.3 What the update adds to the base

- **Migrations:** the contract link table, the public page registry, the banner order setting row, the structured price columns on the module record, invoice import columns (section 6.4), and the move of billing records from JSON to rows with a backfill that reconciles every cent.
- **Settings:** modules.public_page_rate_per_minute (60), modules.public_page_max_bytes (10 MB), a per-operation service call limit for each CORE-30 operation (default 120 a minute), modules.contract_call_max_bytes (25 MB).
- **Scopes:** contracts:call, contracts:provide, public_pages:serve, banner:show.
- **Events:** module.contract_linked, module.contract_unlinked, invoice.imported.

### 4.4 Build order and acceptance

Order: CORE-36 first, because modules and later items depend on the fixes; then CORE-30; then CORE-31, CORE-32, CORE-33 and CORE-34 in parallel; then CORE-35 and CORE-37.

CU2-01 Every CORE item's tests pass against Postgres, and each new operation is in openapi.json, on /mcp, and refused without its scope.

CU2-02 A service call on every CORE-30 operation leaves out a walled matter's records and answers not_found on a walled get; lifting the wall returns them on the next read.

CU2-03 A contract call reaches only a provider the admin linked; unlinking stops it at once with contract_unlinked; neither module ever receives the other's address.

CU2-04 A public page serves with no session, refuses an operation not in public_operations, and answers 429 past the rate setting.

CU2-05 Every row CORE-36 names is closed in CONTRIBUTOR-GAPS.md, each with a test that failed before the fix.

CU2-06 After the billing move, every invoice, payment and expense reads the same through the API as before, to the cent, and a module foreign key to core.invoices installs and holds.

CU2-07 matter-clock and the five batch 1 modules install, run and uninstall on the updated core with no change to their packages.

CU2-08 The update applies overnight with no failed requests during the core's update load test, and a fresh install reaches first-run setup with no module installed.

## 5. Shared module rules

Every rule in batch 1 PRD section 5 holds: manifest, data, access, events, help and agent endpoints. These change or add:

- **Code.** Go standard library and the kit's dependencies, server-rendered HTMX pages, a Dockerfile on a distroless runtime, and serve and package subcommands. mo-estate-planning is the one exception, in section 16.
- **Repos.** Each lane writes only its own repo. A lane that needs a core change files it in CONTRIBUTOR-GAPS.md through the module-core lane; it never edits the core repo.
- **CI.** Each repo runs gofmt, go vet, go test -race against a Postgres 17 service, togavsu-module check -installable -strict package, and a docker build, as the batch 1 repos do. Each also gets a release workflow (section 17.5).
- **Contracts.** A consumer works when no provider is linked and says so on screen, in plain words naming what to install.
- **Client screens.** A module's client pages come through client-portal's client page slots (batch 1). A module with client screens works without client-portal installed, and shows staff "Client portal not installed" where a share would go.
- **Synthetic data.** Every acceptance test uses batch 1's fixture firm: Example Law LLC, attorney Jordan Testwell (bar MO 00001), matter 2026-0001 Sample v. Placeholder, client Avery Sample, opposing party Riley Placeholder, county Testcounty. Discovery fixtures come from the fictitious set in Unified's docs/model-comparison/fixtures. No real client document is ever a fixture.

## 6. Core: migration import, opening invoices

### 6.1 Purpose

A firm moving onto Togavsu brings each client's open balance. This puts those balances in as real invoices without faking their history, so collections, the client portal, statements and trust replenishment work from day one. It lives in the core as core PRD section 8.22, Migration import, because every firm that switches needs it.

### 6.2 Kept from Unified

From Unified's opening AR import PRD:

- A staff form with matter, historical invoice number, invoice date, amount due, due date and an optional message.
- One line on the invoice: "Balance forward as of [date]".
- It lands as sent and never touches the invoice number sequence.
- It refuses a number at or above invoice_number_start, a duplicate number, an amount of zero or less, or a missing matter.
- The original invoice PDF attaches as the document of record and the client sees it in the portal.
- An invoice_imported timeline event.
- Void works on a lineless invoice.
- An optional amount paid to date.

### 6.3 Screens

- **Admin page, Migration import tab, Opening invoices.** The single form above, and a CSV upload with the same columns plus contact email and the original PDF's file name. The upload shows a preview with every row's result before anything is written. The whole file is written in one transaction or not at all.
- **Matter billing tab.** An imported invoice shows "Imported" beside its number and opens its document of record.

### 6.4 Behavior

- The form and the CSV both write through the existing bulkInvoice endpoint, which already takes historic invoices with reconciled cents. The core adds three fields to its InvoiceImport body: source (form, csv or api), external_ref, and document_of_record_file_id.
- An imported invoice has one adjustment line, "Balance forward as of [date]", status sent, its historical number, and imported true.
- Amount paid to date, when given, posts as one core payment of method other, marked imported, so the balance due is right and no money moves.
- external_ref is unique per firm, so a second run of the same CSV skips rows already in and reports them.
- The client portal and statements show the document of record in place of a rendered invoice.
- Importer modules (MyCase, Clio, later) use the same endpoint with source api.
- Opening trust balances go in through ordinary trust deposit entries, which the core already has.

### 6.5 Acceptance

IMP-01 The form makes a sent invoice with one "Balance forward as of" line, its historical number and imported true; the next normal invoice takes the next number in the sequence, unchanged.

IMP-02 A number at or above invoice_number_start, a duplicate number, an amount of zero or less, or a missing matter is refused with a message naming the reason, and nothing is written.

IMP-03 A CSV of 500 rows with one bad row writes nothing and the preview names the bad row; with the row fixed, all 500 land in one transaction.

IMP-04 Re-running the same CSV writes nothing new and reports every row as already imported by external_ref.

IMP-05 Amount paid to date posts one imported payment and the balance due equals amount due less amount paid.

IMP-06 The client sees the document of record in the portal for an imported invoice, and staff open it from the billing tab.

IMP-07 Voiding an imported invoice works and logs the void; the sequence is untouched.

IMP-08 The collections panel, aging and statements include imported invoices exactly like others.

## 7. Intake (intake)

### 7.1 Purpose

Takes in new matters: staff phone intake, a public intake flow on the firm's site, and questionnaires sent to clients with uploads. The firm builds its own forms. The module ships one general firm intake questionnaire and no firm's own practice-specific questionnaires.

### 7.2 Kept from Unified

- **Phone intake on one form:** caller (first, last, email, phone required), matter details (practice area, referral source, situation up to a length setting, Emergency checkbox), appointment (date and time chips, format in person, video or telephone), payment (card through the payment processor, check, cash, waived returning client, pro bono) and call notes.
- **The duplicate guard before any write:** a contact matched by email or E.164 phone. None makes a new contact, one reuses it, more than one answers 409 ambiguous_contact with a picker. A matter in the same practice area opened or closed within a setting's days (90) answers 409 existing_matter with attach or force; a forced one logs an event.
- **One logical write:** contact, phone, matter, client party, payment, calendar event and timeline event, with the core's bulk and idempotency keys so a retry never doubles anything. A declined card leaves a record of the decline and writes no matter. The portal account is made after the matter exists, and its failure never undoes a paid matter.
- **The public flow:** orientation, triage, booking, payment and questionnaire, with HMAC step tokens, per-IP limits, the lead recorded before payment, terms consent stored with version, IP and user agent, the slot checked again before payment, and the amount set and verified on the server.
- **Forms:** tracks, screens and fields with conditions; triage that maps a pick to one or more tracks and merges shared screens; disqualifier rules that flag and never block; one answer row per matter and question; autosave; edits audited with old and new value and the editor's role; submit validates and the form stays editable; masked SSN.
- **Uploads:** PDF, JPG and PNG by default, size limit setting (10 MB), checked by extension, MIME and magic bytes. Each upload is a core file on the matter, visible to the client, and the client can delete their own.
- **Booking rules,** each a setting: standard consults from the 5th business day out to 34 days, 30 minutes; emergency consults from now to 4 days, 60 minutes; no weekends or federal holidays; a 15-minute grid; an all-day calendar entry with the firm's chosen title marks a video-only day.
- **Lessons kept as rules:** record the lead before payment; never trust an amount from the browser; lock submit against a double charge; day strings in the firm's zone; the consult event links to the matter; a track change after booking is audited; never re-parse decoded JSON (SSN leading zeros); triage asks about the client's situation in plain words, because clients know the shape of their problem, not its name.

### 7.3 Screens

- **Phone intake:** staff page and quick create New intake call.
- **Intake list:** home tab with leads, submitted questionnaires and flagged answers.
- **Matter tab Questionnaires:** sent forms, progress (answered of total per screen), answers with edit history, flags, Send another, and request details from the client.
- **Form editor (admin):** tracks, screens, fields, conditions, triage map, disqualifier rules, and a preview as staff, client and public.
- **Public pages:** /p/intake/start and the steps after it (CORE-32).
- **Client pages:** the questionnaire through client-portal's slot.
- **Widget:** New intake this week.

### 7.4 Behavior

- **Forms are data.** A form is a versioned definition in mod_intake built on the forms kit (CORE-33). Editing a form makes a new version; answers already given keep the version they were given on.
- **The general firm intake questionnaire** ships as the seed form, written new and firm-neutral: about you, contact details, other people involved (for the conflict check), what happened and when, deadlines and court dates you know of, documents you have (upload), how you heard about us, and consent. It holds no firm name, fee, town, attorney, notary or practice-specific question. The firm edits or copies it.
- **No veterans evaluations and no estate planning questionnaires** ship with intake. Estate planning questionnaires ship in mo-estate-planning.
- **Conflict check.** Phone intake and the public flow both run the core conflict check on the caller and every other person named, as advisory. Hits show to staff on the intake and never block or show to the public.
- **Payment.** Consumes the payment processor contract from batch 1 (lawpay-docuseal). With none linked, the card option is hidden and check, cash, waived and pro bono remain.
- **Booking** reads availability from the core calendar (previewAvailableDates and listCalendarEvents) and writes a confirmed calendar event linked to the matter. With the phone module and a meetings provider linked, a video consult gets its meeting link (section 9.4).
- **Fees** for consults are module settings, by practice area, with no default amount.
- **Payment outage watch.** No successful card payment while the public flow had payment attempts for a setting's hours (24) notifies the admins.

### 7.5 Data

Schema mod_intake: forms, form_versions, triage_maps, disqualifier_rules, form_sends (matter, contact, form version, state), answers (one row per send and question, state answered, skipped, idk or submitted), answer_edits, uploads (extension of file), leads (contact id, source, step reached, consent record), bookings (calendar event id, format), intake_calls, received_events. Masked answers are sealed through the module secret store; no SSN is ever in plain text in a table, log or event. Published view intake_summary (matter, source, form, submitted at) under views:intake.intake_summary:read.

### 7.6 Permissions, events and settings

- **Required scopes:** contacts:read, contacts:write, matters:read, matters:write, conflicts:read, conflicts:write, calendar:read, calendar:write, files:read, files:write, notes:write, events:read, events:write, settings:read, public_pages:serve.
- **Optional:** contracts:call (payment and meeting links), client_access:write (portal accounts), notifications:write.
- **Events:** subscribes to matter.closed and file.trashed; writes intake.call_taken, intake.lead_recorded, intake.questionnaire_sent, intake.questionnaire_submitted and intake.flagged.
- **Settings:** situation length (500), existing matter window days (90), upload types, upload size, the booking rules, consult fees by practice area, video-day calendar title, payment outage hours (24), public flow on or off (off).

### 7.7 Acceptance

MOD-ITK-01 The package installs, creates mod_intake, shows its scopes, public pages and public operations with reasons; declining a required scope cancels the install.

MOD-ITK-02 Phone intake for a new caller writes contact, phone, matter, client party, calendar event and timeline event; a retry with the same key writes nothing new.

MOD-ITK-03 A caller whose email matches two contacts answers 409 ambiguous_contact with both; picking one reuses it.

MOD-ITK-04 A caller with a same-practice-area matter closed 30 days ago answers 409 existing_matter; force writes a new matter and logs the force.

MOD-ITK-05 A declined fake card writes no matter and leaves a decline record; an approved one writes the payment through the core.

MOD-ITK-06 A failed portal account step leaves the paid matter in place and shows staff "Portal account not made" with Retry.

MOD-ITK-07 The public flow records the lead before payment, refuses a changed amount, rechecks the slot, and stores consent with version, IP and user agent.

MOD-ITK-08 The public flow answers 429 past the rate setting and refuses a tampered step token.

MOD-ITK-09 The seed questionnaire renders for a client, autosaves, works offline and syncs, submits, and stays editable with every edit audited.

MOD-ITK-10 A masked SSN with a leading zero saves, reads back exactly and never appears in a table, log, event or response in plain text.

MOD-ITK-11 An upload of a renamed EXE is refused by magic bytes; a PDF lands as a core file on the matter.

MOD-ITK-12 Editing a form makes a new version; an answer given on version 1 still shows against version 1.

MOD-ITK-13 A disqualifier rule flags the answer for staff and the client can still submit.

MOD-ITK-14 The conflict check runs on every named person; a hit shows on the staff intake and never on a public page.

MOD-ITK-15 Booking offers only slots the rules and the core calendar allow, in the firm's zone, across a daylight saving change.

MOD-ITK-16 With no payment processor linked, card is hidden and the other methods work.

MOD-ITK-17 Every screen action has an agent endpoint, including phone intake.

## 8. Discovery (discovery)

### 8.1 Purpose

Handles written discovery on a matter: requests served on the firm's client, the client's answers, firm review, objections, privilege, the served response, and answers received from the other side with their analysis. It also handles producibility, exhibit numbers and production sets. It follows the RogsRFP approach Patrick used, which started from a document already on the matter.

### 8.2 Kept from Unified

- **Start from a document on the matter.** A Discovery action on a PDF, DOC or DOCX file asks Requests received or Answers received and links the file. Nothing is copied.
- **Parse from Doc Tender's Markdown copy.** Doc Tender already makes a Markdown copy of every file, with OCR, so the module reads that rendition instead of running its own OCR or vision pass.
- **Definitions and instructions** extracted by rule, with Unified's Stage 7 fix so a blank line never cuts a section short.
- **Metadata:** title, type (interrogatories, requests for production, requests for admission, or mixed), serving party, date served, and the response deadline from a rule setting (Missouri default: served plus 30 days). Staff can correct the type, and reprocessing never overwrites the correction.
- **Questions,** per item: number, exact text, plain-language version, type, objection flags limited to the library's keys, sub-parts, answer type and a validation hint built from the document's definitions and instructions. Requests for admission are split into items too, which Unified didn't do.
- **Check on every client save:** every element the question calls for, for every item, and the document's own definitions applied literally. The result is pass, needs attention, fail or unchecked, with a plain message and one "Missing:" line. It never blocks. A checker error shows unchecked, never pass. A result is written only if the answer hasn't changed since the check.
- **The client flow:** approve, share, the client signs in by the portal's sign-in link, answers with uploads per question, saves on blur, on Next and Back and on leaving the page, history on every change, submit locks and notifies, and Supplement after the response is served.
- **The review flow:** notes, come back to this, the objection picker (library text into an editable box), privilege claim, versioned firm answer apart from the client's answer, Firm review done, then Attorney approved.
- **Matter flags,** computed and never stored: "Client completed: review", "Firm reviewed: attorney review", "Client supplement: review". The role names are labels from settings, not people's names.
- **The response export:** DOCX in US Letter with the caption, each question with the latest firm answer or else the client's, objection text then "Subject to and without waiving the foregoing objection, [role] states:", the signature block and certificate of service; Supplemental Answers the same way; upload-only answers list the documents produced. The party role comes from the matter's client position, asked once if missing.
- **Answers received,** each pass on its own and saved as it finishes: split by rule, inventory (answered, objected, blank), people (including organizations, which Unified dropped), sufficiency, consistency, candor (labeled internal and never in an outgoing document), and the admissions pass from the original intake-v1 tool, which Unified lost.
- **Outputs from answers received:** the report filed to the matter, a motion to compel (Count I blank or deficient answers, Count II one section per objection), and a Golden Rule letter addressed to the opposing counsel party.
- **Producibility and exhibits:** unreviewed, discoverable or privileged per file; exhibit numbers as numerals for petitioner or plaintiff and letters (A to Z, then AA) for respondent or defendant; an unknown side asks and never guesses; numbers frozen and never reused; the stamp goes on a derivative copy and the original stays untouched; a per-user permission to mark, with recommendations from everyone else.

### 8.3 Fixes over Unified

- **One privilege record.** Per-question privilege claims, file privilege marks and the served privilege log all read and write one table.
- **The privilege log takes the next exhibit number** for the matter's side, never a hard-coded "Exhibit A".
- **Client answer uploads** come in unreviewed and can be marked producible and numbered like any file.
- **Production sets:** pick discoverable files, Bates-stamp derivative PDFs with a prefix and start number from settings, and serve the privilege log beside them.
- **Templates are firm data.** The response, motion and letter templates are module library files the firm edits, with no firm identity baked in. The shipped motion template states the current Missouri standard of relevance and proportionality under Rule 56.01(b)(1) and leaves rule citations as fields the attorney confirms.
- **The client form PDF wraps text,** because the module renders it through the core's conversion instead of drawing it by hand.

### 8.4 Screens

- **Matter tab Discovery:** sets with status and flags, the set page (instructions, definitions, questions with plain text, flags, hints; split and merge with 5a, 5b and "3 to 5" numbering), the review panel with history and word diff, the answers received view with one tab per pass, Exhibits, Productions and Privilege log.
- **Matter action** Start discovery from file; matter header flag; matters list flag.
- **Home tab Discovery:** every open set across matters the viewer can see, by deadline.
- **Admin:** objection library (key, label, text with {{party}} and {{request_noun}}), response templates, deadline rule, Bates settings, who may mark producibility.
- **Client pages:** the answer flow and review page through client-portal's slot.
- **Widget:** Discovery due in the next 14 days.

### 8.5 Behavior

- **Processing runs in the background** as service calls (CORE-30 renditions), one pass at a time, each saved when it finishes. A pass that fails shows its name and Retry, and the others stand.
- **The orchestrator follows the RogsRFP pattern:** narrow passes, one competence each, per-question passes in chunks of a setting's size (15).
- **AI tasks:** discovery.metadata, discovery.questions, discovery.validate, discovery.inventory, discovery.people, discovery.sufficiency, discovery.consistency, discovery.candor, discovery.admissions. Each goes through createAiCall, so the firm picks the model per task in the core's AI settings.
- **Deadlines.** The response deadline is a core deadline on the matter, with the set linked, so it shows on the core calendar.
- **People found** in answers received can be added as contacts with role witness, after the duplicate check.
- **Producibility** is an extension of core files in mod_discovery. Exhibit counters live per matter in mod_discovery.
- **Exports** are DOCX built in the module and published as core files with status draft and attorney-only; Make final PDF uses the core conversion.

### 8.6 Data

Schema mod_discovery: sets (source file id, type and override, status, metadata, approval stamps), set_texts (definitions, instructions), questions, answer_history, firm_answers, supplements, privilege_entries, objections, people_found (contact id once added), analyses (per pass), file_producibility (extension of file), exhibit_counters (extension of matter), exhibit_assignments, recommendations, productions, production_items, templates (library file ids), received_events. Published views exhibits (file, matter, exhibit number, producibility) under views:discovery.exhibits:read and privilege_log under views:discovery.privilege_log:read.

### 8.7 Permissions, events and settings

- **Required scopes:** matters:read, contacts:read, files:read, files:write, doc_tender:read, deadlines:read, deadlines:write, notifications:write, events:read, events:write, settings:read, ai:use.
- **Optional:** contacts:write (add witness), editor:run (final PDF), client_access:read.
- **Events:** subscribes to file.updated, file.trashed, doc_tender.category_updated; writes discovery.set_started, discovery.shared, discovery.client_submitted, discovery.firm_reviewed, discovery.attorney_approved, discovery.served, discovery.exhibit_assigned, discovery.production_served.
- **Settings:** response days (30), deadline rule text, chunk size (15), upload size (100 MB), Bates prefix and start, role labels, who may mark producibility, and the notify list for client submissions.

### 8.8 Acceptance

MOD-DSC-01 The package installs with its scopes and creates mod_discovery with every table and view.

MOD-DSC-02 Starting from a fixture set of interrogatories reads its Markdown rendition and produces every question with number, exact text, plain text, type and hint, matching the fixture's answer key within the error count Unified's Stage 7 comparison set.

MOD-DSC-03 Definitions with blank lines between items are all extracted.

MOD-DSC-04 A requests for admission fixture splits into its items.

MOD-DSC-05 A type correction survives reprocessing.

MOD-DSC-06 A short client answer gets needs attention with a "Missing:" line and the client can still go on; a checker failure shows unchecked.

MOD-DSC-07 Every client save that changes text writes one history row; an unchanged save writes none.

MOD-DSC-08 Submit locks the answers, notifies the list, and raises the flag; Firm review done and Attorney approved move the flag and clear it.

MOD-DSC-09 The export puts the firm answer over the client's, the objection text before the subject-to line, and the matter's party role; a missing client position asks once.

MOD-DSC-10 Answers received runs every pass, saves each as it ends, and a failed pass shows Retry while the others stand.

MOD-DSC-11 The admissions pass lists the fixture's planted admission; the people pass lists the fixture's organization.

MOD-DSC-12 Candor output never appears in the report, motion or letter.

MOD-DSC-13 Exhibits for a respondent are letters and for a petitioner numerals; an unknown side asks; un-marking leaves a gap and the number is never reused.

MOD-DSC-14 The stamp lands on a derivative and the original file's bytes are unchanged.

MOD-DSC-15 The privilege log takes the next exhibit number on a respondent matter with exhibits A to C already used.

MOD-DSC-16 A production set Bates-stamps its files in order with the prefix and serves the privilege log beside them.

MOD-DSC-17 A user without the producibility permission makes a recommendation; accepting it applies the mark in one write.

MOD-DSC-18 The response deadline appears as a core deadline on the matter.

MOD-DSC-19 Every screen action has an agent endpoint.

## 9. Phone and meetings (phone)

### 9.1 Purpose

The provider-neutral home for calls and meetings: the call log, triage, click-to-call, the softphone panel, voicemail and recordings filed to matters, and meeting capture. It talks to no phone company. A provider module (Zoom, Google, or another author's) feeds it through the phone.provider.v1 and meetings.provider.v1 contracts. A firm installs only the providers it uses.

### 9.2 Kept from Unified

Unified already split this in October: a comms event contract with opaque provider ids, pass-through ISO times, and artifacts as fetchers so the core never sees a provider token or URL. The module ports that contract as phone.provider.v1 and meetings.provider.v1:

- **Events:** call.completed, voicemail.ready, recording.ready, meeting.started, meeting.ended, meeting.participant, meeting.recording.ready.
- **Fetch operations:** artifact (bytes and type), transcript (available, text, type, reason), summary (text or none).
- **Outcome per event:** processed, unmatched, pending_disposition or failed.
- **Provider operations:** softphone descriptor (embed address, allowed origin, message map), place call (when the provider supports it), create meeting link, and staff mapping list.

And from Unified's Zoom work:

- **Call log fields:** provider call id (upsert key), staff user, external number in E.164, contact and matter when matched, direction, result (connected, missed, voicemail, declined, busy, failed, no answer, other), start, end, duration, recording, transcript and voicemail file ids, voicemail transcript, AI summary note, placed from Togavsu, and triage state (auto, pending, manual, dismissed, orphan).
- **Matching:** the contact only when exactly one contact holds the number; the matter only when that contact has exactly one open or on-hold matter. Anything else leaves it for triage.
- **Number classes:** spam, solicitation, vendor, referral source, opposing counsel general, court clerk, expert, client matter, personal, other; auto-dismiss applies to future calls.
- **Triage** for inbound calls that didn't connect: assign or re-link matter, mark handled, dismiss, classify number. Assigning files the recording and transcript to the matter.
- **Click-to-call** from matter people, the overview card and contact phone rows, through the softphone, paired to the finished call by number and staff within a setting's window (6 hours).
- **Filing:** recordings, transcripts and voicemails become core files on the matched matter, idempotent, and the call record survives any download failure. A file needs a matched matter; unmatched artifacts wait in triage.
- **Backfill** through the provider marks backfilled calls auto, so triage isn't flooded.
- **Transcripts** the provider can't give fall back to Doc Tender, which transcribes filed audio.

### 9.3 Screens

- **Home widget Calls to triage.**
- **Calls page:** work queue (calls and meetings to place, handle or clear, pending transcripts) and health (provider link, last event, counts).
- **Softphone panel:** a sidebar panel that loads the linked provider's embed through the frame bridge.
- **Click-to-call buttons** as matter items and contact phone rows.
- **Matter tab Calls and meetings.**
- **Admin:** staff mapping, number classes, who sees the Calls page (staff and attorney, or attorney only).

### 9.4 Behavior

- **Events arrive by contract** from the linked provider, each handled once by event id.
- **Click-to-call** writes an outbound intent and asks the softphone to dial. A contact page with no single open matter offers a matter picker instead of guessing.
- **Meeting links.** When intake or a staff user books a video meeting, the module asks the linked meetings provider for a link and writes it on the core calendar event.
- **Meetings** match by the calendar event that holds the meeting id first, then participant emails, then the host, each needing one contact and one open matter.
- **AI summaries** come only from the provider. The module makes none of its own.
- **Phone intake link.** With intake installed, a triaged call offers Start intake from this call, prefilling the number.
- **No provider linked:** every page says "No phone provider is linked. Install a provider module such as Zoom or Google Voice and Meet."

### 9.5 Data

Schema mod_phone: calls, call_artifacts, outbound_intents, number_classes, meetings, meeting_participants, staff_mappings (extension of user), received_events. Every time column is timestamptz; end before start is refused at write. Published view call_log (call, matter, contact, direction, result, start) under views:phone.call_log:read.

### 9.6 Permissions, events and settings

- **Required scopes:** contacts:read, matters:read, files:write, notes:write, calendar:read, calendar:write, events:read, events:write, contracts:call, settings:read.
- **Optional:** doc_tender:read (transcript fallback status).
- **Consumes:** phone.provider.v1, meetings.provider.v1.
- **Events:** writes call_associated, call_reassociated (once per change), call_dismissed, meeting_associated.
- **Settings:** intent window hours (6), Calls page access, auto-dismiss default.

### 9.7 Acceptance

MOD-PHN-01 With no provider linked, the module installs and every page names what to install.

MOD-PHN-02 A fake provider's call.completed for a number one contact holds, with one open matter, logs the call matched to both.

MOD-PHN-03 A number two contacts hold logs the call unmatched and puts it in triage.

MOD-PHN-04 Assigning a matter files the recording and transcript to it, idempotently.

MOD-PHN-05 A download failure leaves the call record whole and shows the artifact as pending.

MOD-PHN-06 Click-to-call from a contact with two open matters shows a picker; the finished call pairs to its intent.

MOD-PHN-07 An auto-dismiss class dismisses the next call from that number and leaves earlier ones alone.

MOD-PHN-08 A backfill of 1,000 calls marks them auto and adds none to triage.

MOD-PHN-09 Times show the same on every screen in the firm's zone across a daylight saving change.

MOD-PHN-10 A video booking from intake gets a meeting link from the fake meetings provider on the calendar event.

MOD-PHN-11 A re-association writes one event, not two.

MOD-PHN-12 Every screen action has an agent endpoint.

## 10. Zoom (phone-zoom)

### 10.1 Purpose

Connects Zoom Phone and Zoom Meetings to the phone module.

### 10.2 Behavior

- **Sign-in:** a Server-to-Server OAuth app the firm admin creates, with account id, client id and secret entered at runtime. The setup tab lists the read scopes the module needs, the least-privilege set from Unified's scope plan, and nothing more.
- **Webhooks** through the core's inbound webhook item from batch 1: the CRC check, the HMAC over the raw body, a five-minute replay window, stored first and acknowledged at once, then processed. A forged event is stored as dismissed.
- **Phone events:** phone.callee_call_log_completed, phone.caller_call_log_completed, phone.voicemail_received, phone.recording_completed, each turned into a contract event.
- **Meeting events:** meeting.started, meeting.ended, meeting.participant_joined, meeting.participant_left, recording.completed.
- **Fetches:** call history (not the retired call logs endpoint), recordings, voicemails and their transcripts, recording transcripts, meeting summaries (with the double-encoded meeting uuid).
- **Softphone:** Zoom Phone Smart Embed. The descriptor gives the embed address, the one allowed origin, and the message map: ready, init config, ringing, connected, ended, call log completed, contact match (answered from the phone module's matching), AI call summary, make call. The parser accepts the known variants of each field name.
- **Place call** goes through Smart Embed's make call, because Zoom has no server-side callout.
- **Create meeting link** makes a Zoom meeting for the booking and returns its join address and id.
- **Backfill** for a date range, through the same path, marked backfill.

### 10.3 Acceptance

MOD-ZOM-01 The CRC check answers correctly; a bad signature or a stale timestamp is stored dismissed and makes no call.

MOD-ZOM-02 Each fake phone and meeting event becomes the right contract event in the phone module.

MOD-ZOM-03 A voicemail with transcription status pending is fetched again later; status none records no transcript.

MOD-ZOM-04 A recording transcript refused by Zoom records transcript pending and leaves the fallback to Doc Tender.

MOD-ZOM-05 The softphone descriptor pins the origin; a message from any other origin is ignored.

MOD-ZOM-06 Create meeting link returns a join address the phone module writes on the calendar event.

MOD-ZOM-07 No test reaches zoom.us; the fake answers every call.

## 11. Google Voice and Meet (phone-google)

### 11.1 Purpose

Connects Google Meet and Google Voice to the phone module.

### 11.2 Behavior

- **Sign-in:** a service account with domain-wide delegation, or OAuth for the firm admin, entered at runtime. Scopes are listed on the setup tab.
- **Meet:** create meeting link adds Meet conference data to the booking's calendar entry; conference records, participants, recordings and transcripts come from the Meet REST API, and new-record notices from the Workspace Events API, each turned into meetings.provider.v1 events.
- **Voice:** call activity from the Workspace Admin Reports Voice log events, where the firm's Google edition provides them, turned into call.completed and voicemail.ready events. Click-to-call opens Google Voice with the number. There's no embedded softphone, because Google offers none to third parties.
- **The build confirms** the Reports API carries Voice call events before writing that part. If it doesn't, Voice in 1.0.0 is click-to-call only, and the listing and help say so.

### 11.3 Acceptance

MOD-GOO-01 Create meeting link writes Meet conference data on the fake calendar entry and returns the join address.

MOD-GOO-02 A fake conference record with two participants and a transcript becomes meeting.ended, two participants and a transcript the phone module files.

MOD-GOO-03 Fake Voice log events become calls in the phone module; without them, click-to-call still works and the health tab says Voice capture isn't available.

MOD-GOO-04 No test reaches a Google host.

## 12. Workflows (workflows)

### 12.1 Purpose

Gives each practice area its standard steps. A workflow template is a versioned list of tasks, deadlines, calendar events, documents and messages, timed from named milestones. Staff apply it to a matter by hand, or a trigger applies it. The module also holds the firm's tasks, because the core has no tasks record.

### 12.2 Kept from Unified

Unified's placeholder named the model: per-practice-area templates of tasks, calendar events and documents, applied to a case by hand, due dates set in weekdays from named milestone dates, and templates versioned so an edit never changes a case it was already applied to. It also named the trigger side: workflows that fire when a condition is met and assign tasks, attach documents and send messages.

### 12.3 Screens

- **Home tab Tasks:** my tasks, team tasks, by due date, with filters.
- **Widget My tasks.**
- **Matter tab Workflow:** applied workflows, their steps and milestones, and Apply workflow.
- **Matter item** Add task; quick create Task.
- **Admin, Workflow templates:** steps, milestones, offsets, assignee rules, triggers and version history.

### 12.4 Behavior

- **Steps** are of five kinds:
  - task, in mod_workflows
  - deadline, a core deadline
  - calendar event, a core calendar event
  - document, generated through the documents.generate.v1 contract, which batch 1's documents module provides in 1.1.0
  - message, through core mail
- **Timing.** Each step has an offset in business days (or calendar days) from a named milestone, such as Matter opened, Petition filed, Answer due or Trial. A milestone's date is set by hand or by a step completing, and moving it moves the open steps that hang on it.
- **Assignees** by role on the matter (responsible attorney, paralegal) or a named user, from core matter parties and users.
- **Versioned templates.** Applying takes the current version; later edits never touch it.
- **Triggers** on core events: matter.created or matter.updated with a practice area and a field value, deadline.updated to done, calendar_event.created of a kind, a file categorized by Doc Tender, an intake questionnaire submitted (with intake installed). A trigger can apply a workflow or run one step.
- **Messages wait for a person by default.** A message step makes a draft for the assigned user to send. The admin can mark a message step auto-send, and the template shows that plainly.
- **Background runs** are service calls (CORE-30). Every run is logged with its trigger and result, and a failed step shows its error and Retry.

### 12.5 Data

Schema mod_workflows: templates, template_versions, milestones, steps, triggers, applications (matter, version), matter_milestones, tasks (title, matter id, assignee user id, due, status open, done or waived, source step), task_comments, runs, received_events. Published view tasks under views:workflows.tasks:read.

### 12.6 Permissions, events and settings

- **Required scopes:** matters:read, contacts:read, users:directory, deadlines:read, deadlines:write, calendar:read, calendar:write, events:read, events:write, notifications:write, settings:read.
- **Optional:** contracts:call (document steps), mail:send (message steps), notes:write.
- **Consumes:** documents.generate.v1.
- **Events:** subscribes to matter.created, matter.updated, matter.closed, deadline.updated, calendar_event.created, doc_tender.category_updated, and intake.questionnaire_submitted when present; writes workflow.applied, workflow.step_done, task.created, task.done.
- **Settings:** business day calendar (weekdays, federal holidays), default offset unit, task due reminder hours.

### 12.7 Acceptance

MOD-WFL-01 Applying a template with a task, a deadline, a calendar event and a document step creates all four, timed from Matter opened in business days, skipping a holiday.

MOD-WFL-02 Moving a milestone moves the open steps on it and leaves done steps alone.

MOD-WFL-03 Editing the template after applying leaves the applied matter's steps unchanged.

MOD-WFL-04 A trigger on matter.created for a practice area applies the workflow once, even when the event arrives twice.

MOD-WFL-05 A message step makes a draft by default; an auto-send step sends through fake core mail.

MOD-WFL-06 With no documents provider linked, a document step shows "Install the documents module" and the rest of the workflow runs.

MOD-WFL-07 A walled matter's tasks never show to a user outside the wall, on the tasks tab, widget or search.

MOD-WFL-08 Every screen action has an agent endpoint.

## 13. Google account banner and NotebookLM (google-notebooklm)

### 13.1 Purpose

Two small pieces that go together. A banner warns staff when the browser's Google account isn't a firm account, so NotebookLM opens under the right account. A matter panel creates and opens the matter's NotebookLM notebook and sends documents to it.

### 13.2 Kept from Unified

- **Banner:** a red bar on staff pages when the browser's Google account isn't on the firm's list; Google Identity Services silent prompt, an 8-second wait, the token checked on the server for audience, issuer, expiry and verified email; the result cached for 10 minutes.
- **NotebookLM panel** on the matter documents tab: Create notebook titled "{matter number} {matter name}", Refresh, Open in NotebookLM in its own window, read-only Sources and Notes, and a bulk Send to Notebook on the documents list. Allowed types pdf, docx, doc, pptx, odt, rtf, txt, md, csv, tsv and epub, under 200 MB, and the file must belong to the matter. Creating a notebook shares it with every active staff member as editor, without a notice email.

### 13.3 Fixes over Unified

- The firm's account list is never sent to the browser; the server answers only allowed or not.
- Renaming a matter offers to rename its notebook.
- Sources and notes are cached per matter for a setting's minutes (5) instead of called on every load.

### 13.4 Behavior

- **The banner** is the module's staff_banner page (CORE-34).
- **NotebookLM** goes through a NotebookLM MCP connector the firm runs, with its address and bearer token entered at runtime, using its tools notebook_create, source_list, studio_list, source_add, share_status and share_set_user. The listing and help say the module needs that connector. The connector sits behind an adapter so a second backend can come later.
- **Send to Notebook** hands the connector a short-lived signed file address from the core's file publication grant, never the file bytes through the browser.
- Templated prompts are left for later, as Patrick decided.

### 13.5 Data, permissions and settings

- **Schema mod_google_notebooklm:** notebooks (extension of matter), sources (extension of file), share_records, received_events.
- **Required scopes:** matters:read, files:read, users:directory, banner:show, events:write, settings:read.
- **Settings:** Google client id, firm accounts list (secret), banner cache minutes (10), NotebookLM connector address and token (secret), source cache minutes (5).
- **Events:** writes notebook_created and notebook_source_added.

### 13.6 Acceptance

MOD-NBL-01 A fake token for a firm account hides the banner; any other account shows it; the account list never appears in a browser response.

MOD-NBL-02 Create notebook makes one notebook per matter, titled from the matter, and shares it with every active staff member through the fake connector.

MOD-NBL-03 Send to Notebook refuses a file from another matter and a type off the list.

MOD-NBL-04 A walled matter's panel never shows to a user outside the wall.

MOD-NBL-05 No test reaches Google or a real connector.

## 14. Matter wiki (matter-wiki)

### 14.1 Purpose

Builds a per-matter wiki from the matter's documents, in the style Andrej Karpathy described for an LLM-kept knowledge base, where every statement points back to the page it came from. It's the firm's work product, scoped to one matter.

### 14.2 Decisions this module carries

These are Patrick's recorded decisions, carried as written:

- The wiki is assembled from Doc Tender's Markdown copies of the matter's files.
- Every fact's source is a document and a page.
- Every assertion carries its declarant.
- Layer 1 is the verbatim text, kept exactly as the source has it.
- Reported speech is two facts, the report and the thing reported, with the derivation recorded between them.
- Verification happens at the point of use: a fact shows its source beside it wherever it's used.
- Privilege is a flag on output.
- The wiki is work product and lives inside its matter.
- Extraction is structural, and relevance is an overlay on top of it.
- Building records what each document says; absence is something an attorney asks about later, so the build never computes it.
- The work runs as narrow passes, one competence each, on the RogsRFP orchestrator pattern.
- Each document gets its own session, with the document byte-identical at the top of the prompt.
- Citations go through exhibit numbers where they exist.

### 14.3 Screens

- **Matter tab Wiki:** the wiki pages, each fact with its source link (document, page, and exhibit number when there is one) and declarant, a filter by declarant, document and relevance overlay, and the build status per document.
- **Matter action** Rebuild from documents; per-document Rebuild.
- **Export** to a Markdown file on the matter, attorney-only, marked work product.

### 14.4 Behavior

- **New and changed files** with a Markdown rendition queue for the build, read as service calls (CORE-30).
- **Passes,** each its own AI task through createAiCall: wiki.structure (sections and pages of the document), wiki.assertions (assertions with declarant and page), wiki.reported_speech (splits reported speech and records the derivation), wiki.relevance (the overlay). Each pass takes one document per session with the document first and unchanged.
- **Citations** read exhibit numbers from discovery's published exhibits view when discovery is installed.
- **Privilege** comes from discovery's privilege view when present and from the file's attorney-only status, and sets the output flag on export.
- **Rebuilding a document** replaces only that document's facts, and keeps the run history.

### 14.5 Data, permissions and settings

- **Schema mod_matter_wiki:** documents_built (extension of file, rendition version, state), layer1_text (file, page, text), facts (file, page, declarant, text, kind), derivations (from fact, to fact, kind), pages, page_facts, overlays, runs, received_events.
- **Required scopes:** matters:read, files:read, files:write, doc_tender:read, events:read, ai:use, settings:read.
- **Optional:** views:discovery.exhibits:read, views:discovery.privilege_log:read.
- **Events:** subscribes to file.created, file.version_created, file.trashed, doc_tender.category_updated; writes wiki.document_built.

### 14.6 Acceptance

MOD-WIK-01 A fixture deposition builds facts each with its document, page and declarant, and layer 1 text matches the rendition byte for byte.

MOD-WIK-02 A fixture sentence of reported speech becomes two facts with a derivation between them.

MOD-WIK-03 With discovery installed and the file numbered, the citation shows the exhibit number; without discovery, the document and page.

MOD-WIK-04 Each pass's request starts with the document unchanged, checked against the fake AI log.

MOD-WIK-05 Rebuilding one document leaves every other document's facts untouched.

MOD-WIK-06 Export is an attorney-only file marked work product, with privileged facts flagged.

MOD-WIK-07 A user outside the matter's wall gets nothing from the wiki on any page, export or endpoint.

## 15. Missouri estate planning (mo-estate-planning), the paid module

### 15.1 Purpose

Drafts Missouri estate planning documents from a client's questionnaire answers: the DocForge engine, its templates and clause library, and its estate planning questionnaires, as one paid module at $150 a month per firm.

### 15.2 Kept from DocForge

- **The engine:** Python 3, Jinja2 with StrictUndefined, Pydantic validation, python-docx output with the firm's legal styles, the family and variant selector, spouse copies, and all-or-nothing assembly: any error in a package discards the whole package and names each problem.
- **Templates:** one Jinja2 file per document with its front matter (document type, variant title, footer, numbering, spouse version, execution method, notarization, witnesses, recording, e-signature eligible), the filters, and the markers for headings, signature, notary, witness and page breaks.
- **The clause library** with its provenance headers and the clause-diff gate.
- **Missouri rules** in the templates: beneficiary deeds under §§ 461.025 and 461.033; the durable power of attorney under § 404.705, notarized and effective at once; the health care power of attorney under §§ 404.800 to 404.865; the living will under § 459.015; the pour-over will under § 474.320; the UETA exclusion under § 432.205; trust code chapter 456; and the irrevocable trust's Missouri situs and solvency affidavit.
- **The questionnaires:** the shared screens (contact, about you, marital status, spouse) and the tracks for revocable trust (and will, amendment, not sure), irrevocable trust, special needs trust and gun trust, rebuilt on the forms kit, with the serializers that turn answers into engine input.
- **Execution routing** from the template front matter: e-signature for trusts, amendments, HIPAA releases, certifications, assignments and gun trusts; never e-signature for wills or pour-over wills; the durable and notarized health care powers of attorney signed in the office; the living will in wet ink.

### 15.3 What ships in the paid listing

- **The provenance gate.** Every template and clause carries a provenance value in its header. The paid package ships only text marked authored by Patrick Nolan or Chariton Media. The gate runs in CI and refuses a package holding anything else.
- **No AI writes template text.** The build never writes, rewrites or edits the legal text of any template or clause. It sets provenance headers and wires templates into the engine; the wording ships exactly as Patrick wrote it.
- **What ships:** the revocable trust family (with its will and amendment), the Missouri irrevocable trust base (MAPT and IDGT), the CRUT, the gun trust and special needs trust families, the living will, the beneficiary deed, the durable and health care powers of attorney and the FERPA release from Patrick's YALE masters, and the Missouri simple will. Every one is marked authored by Patrick Nolan.
- **Firm template sets.** A firm can load its own template set into its own install, in the same format, kept in its own files. Nolan Law Firm's current set can load that way. A firm set never ships in the package or the marketplace.
- **Not in 1.0.0:** the business families (LLC, corporation, nonprofit), which aren't estate planning; the veterans asset protection trust, in line with Patrick's word on veterans; guardianship, which is its own practice area.
- **The listing notice** adds: "These templates are a drafting tool. The installing attorney reviews every document before it's signed."

### 15.4 Screens

- **Matter tab Estate plan:** questionnaires sent and their answers, Generate package (picks family, variant and tier from the answers), generated runs with each document, its execution method and Send for signature where allowed.
- **Client pages:** the estate planning questionnaires through client-portal's slot.
- **Admin:** firm and notary details for the documents, template sets (shipped and firm-loaded), the provenance report, license status.
- **Widget:** Estate plans awaiting signature.

### 15.5 Behavior

- **The engine runs inside the module's image** as a subprocess of the Go server, with no network access, reading the template set from the image or the firm's loaded files. This is the one exception to the Go-only rule, because rewriting the engine would risk the hundreds of conditionals the templates and clause gate depend on.
- **Output** is DOCX published as core files with status draft and attorney-only. The core converts to PDF on request. Doc Tender names and files each document.
- **Execution metadata** travels with each generated file in mod_mo_estate_planning, which fixes DocForge's dropped manifest.
- **Send for signature** uses the signature.request.v1 contract that lawpay-docuseal provides in 1.1.0, and only for documents whose execution method allows it.
- **Fiduciaries and parties** named in the answers become core contacts only when staff confirm, after the duplicate check.
- **The license.** The module reads its license key from its secret settings. The key is an Ed25519-signed statement from the marketplace naming the firm's install id, the module, and the paid-through date, and the module checks it offline against the marketplace's public key built into the image. It renews the key from the marketplace once a day. After the paid-through date plus a grace period setting (14 days), Generate package stops with a plain message; every questionnaire, answer and document already made stays readable and downloadable. The core enforces nothing.

### 15.6 Data, permissions and settings

- **Schema mod_mo_estate_planning:** questionnaire_sends, answers, answer_edits, template_sets, runs, run_documents (extension of file, with execution metadata), confirmed_parties, license_state, received_events.
- **Required scopes:** matters:read, contacts:read, files:read, files:write, events:read, events:write, settings:read.
- **Optional:** contacts:write, contracts:call (signature), editor:run (PDF), client_access:read.
- **Consumes:** signature.request.v1.
- **Settings:** firm and notary details, active template set, grace days (14), license key (secret).

### 15.7 Acceptance

MOD-EST-01 The provenance gate refuses a package holding a clause with no authored-by value and passes one holding only text marked authored by Patrick Nolan or Chariton Media; the shipped template text matches the DocForge source byte for byte.

MOD-EST-02 Every shipped document assembles from its fixture answers, and a fixture with a blank required field fails the whole package and names the field.

MOD-EST-03 The engine runs with no network in the container; a template that tries to read a file outside its set fails.

MOD-EST-04 A firm-loaded template set generates on that install and never appears in the package.

MOD-EST-05 Each generated file carries its execution method; Send for signature shows only for documents that allow it.

MOD-EST-06 A valid fake license generates; an expired one within grace generates and warns; past grace, Generate stops and every earlier document still downloads.

MOD-EST-07 A tampered license key is refused.

MOD-EST-08 The questionnaires run on the forms kit for a client, autosave, and serialize to engine input that matches DocForge's serializer output on the same fixture answers.

MOD-EST-09 Every screen action has an agent endpoint.

## 16. Code rule for mo-estate-planning

The image is built from a slim Python 3 base with the Go server, the engine and the shipped template set. Python dependencies are pinned with hashes. The engine binds to nothing; the Go server calls it with stdin and stdout. Every other shared rule holds.

## 17. Marketplace: paid listings and submission

### 17.1 Price from the manifest

The listing takes its price from the manifest's structured price (CORE-35) at first upload. The author can change the listing price on the marketplace without a new package. A change applies to new subscriptions at once, and to existing ones at their next renewal after a notice period setting (30 days), with the notice emailed to each subscribing firm's admin. This closes the CONTRIBUTOR-GAPS row "listing ignores the manifest's price".

### 17.2 Upload takes the signed file

POST /v1/authors/me/packages takes the kit's signed package file as its body, unchanged. The jq step in MODULE-KIT.md goes away. This closes its CONTRIBUTOR-GAPS row.

### 17.3 Subscriptions and licenses

- **Authors sell through their own Stripe account.** An author connects a Stripe account to their marketplace author account through Stripe Connect. Chariton Media connects its own for mo-estate-planning. The marketplace's platform fee is an operator setting, default 0 percent. Keys are entered by the operator at runtime.
- **A firm subscribes** from the listing through Stripe Checkout, naming its Togavsu install id. The marketplace then issues the license key (section 15.5), shows it once, and sends it to the install, where the admin approves it into the module's secret settings.
- **Renewal.** The marketplace serves the current key at an endpoint the module calls daily with its install id and a signature from the install's key.
- **Cancel** stops renewal; the key runs to its paid-through date.
- **The operator never reviews, tests or warrants a paid module,** the same as a free one. The listing keeps the core PRD 10.2 notice.
- **The marketplace stores** subscriptions and keys in its state, never a card number; Stripe holds payment details.

### 17.4 Public marketplace

The public marketplace deployment, and the marketplace address that replaces the togavsu-marketplace placeholder, wait for Patrick's release word. Until then the build runs and tests a local marketplace, and every listing stays private.

### 17.5 Signing and release

Each module repo gets a release workflow, as batch 1 PRD section 11 describes: build the image, push it to ghcr.io/charitonmedia/togavsu-{id}, sign it with Cosign on the core's release signing path, write the digest into the manifest, sign the package with the Chariton Media author key kept as a secret in each repo, attach the signed package to the module's GitHub release, and upload it to the marketplace. Releases are drafts and images are private until Patrick says otherwise.

### 17.6 Acceptance

MKT-01 A package with a structured price lists at that price; a package with the old string still lists.

MKT-02 Uploading the kit's signed file unchanged succeeds; a tampered one is refused.

MKT-03 A firm subscribes through fake Stripe, gets a license key bound to its install id, and the module accepts it; a key for another install id is refused.

MKT-04 A price change emails subscribers and takes effect at the next renewal after the notice period.

MKT-05 Cancel stops renewal and the key runs out on its date.

MKT-06 No card number or Stripe secret ever appears in marketplace state, logs or responses.

MKT-07 No test reaches Stripe.

## 18. Build plan

### 18.1 Order

1. **Prerequisite:** batch 1's module API update (CORE-01 to CORE-29) merged and released.
2. **Control change (integration lead):** this PRD on main beside the core PRD, the core PRD 8.22 pointer, the nine new repos made from the batch 1 module repo layout, and the controller plan with the lanes below.
3. **In parallel:**
   - module-core lane: CORE-30 to CORE-37 in the order of section 4.4, released as a signed core update. Done when CU2-01 to CU2-08 and IMP-01 to IMP-08 pass.
   - marketplace lane: section 17. Done when MKT-01 to MKT-07 pass.
   - documents 1.1.0 lane: provides documents.generate.v1.
   - lawpay-docuseal 1.1.0 lane: provides signature.request.v1 for any document, not only fee agreements.
4. **Nine module lanes in parallel,** each in its own repo, starting as soon as the kit items they use are on main: intake, discovery, phone, phone-zoom, phone-google, workflows, google-notebooklm, matter-wiki, mo-estate-planning. None waits on another; each tests the contracts it uses against a signed test fixture module that never ships.
5. **Integrate (integration lead):** all nine plus the batch 1 five on one core, the cross-module checks in section 19, guide pages, fresh-install checks.
6. **Sign and release, kept private** (section 17.5).

### 18.2 How it runs

The build runs the way the batch 1 build runs: the build controller, lane agents on GitHub-hosted runners or Cursor-hosted VMs, GitHub as the canonical source, docs/build/WORKFLOW.md as the procedure. Lane agents use sub-agents wherever their work splits. A reporter agent reports after each stage. Nothing builds, tests or installs on Patrick's machines; Render-1 holds only the control checkout and launches cloud jobs. The build sets no time limit or timeout Patrick hasn't approved.

### 18.3 Tests

Every module has unit tests and one Postgres acceptance suite built on pkg/modulekit/coretest, which builds and signs the package with a generated test key, installs it on the composed core, approves its scopes, and drives every MOD criterion with users of every role, a walled matter, and context and agent tokens. Failure paths are part of each criterion. Outside services are fakes and local test servers only, and test helpers refuse any other host.

### 18.4 Review gate

Every PR gets the Codex checkpoint at its exact base and head SHAs; a missing, failed or stale review blocks the merge. Review-bot comments are fixed by the lane, not passed to Patrick. Fix passes: limit passes to fix the same issue to 3, then raise it with Patrick. When automation stops for any reason, the build controller emails Patrick at the stall-alert address naming the issue, the attempts and what's blocking, and work that doesn't depend on it keeps going.

### 18.5 Reporter

After each stage the reporter posts on the tracking issue and the controller emails Patrick: what merged, the criteria that passed, anything that failed and how it was fixed, the simplification result and the debt count.

## 19. Acceptance

The build is done when all of this is true and working in production:

- Module API update 2 and the opening invoice import are merged, released as a signed core update and applied, and pass CU2-01 to CU2-08 and IMP-01 to IMP-08.
- The marketplace passes MKT-01 to MKT-07.
- documents 1.1.0 and lawpay-docuseal 1.1.0 provide their contracts and still pass every batch 1 criterion.
- Each module passes every one of its MOD criteria against Postgres.
- Each module is signed, released as a private draft, and installs from its local signed file and from the local marketplace onto a fresh install of the updated core, and uninstalls, with no core restart.

Shared criteria:

B2-ALL-01 All fourteen modules install together on one core; disabling or removing any one leaves the others and the core working, and a consumer whose provider is removed says so in plain words.

B2-ALL-02 Every action on every new module screen has an agent endpoint, and each module serves its OpenAPI document.

B2-ALL-03 Every module's guide pages appear under its own heading in help and search after install and disappear after uninstall.

B2-ALL-04 No module table, log, page, event or response holds a password, token, API key, secret or plain SSN in any test run.

B2-ALL-05 A staff user outside a wall gets nothing from a walled matter from any module: no row, count, badge, search hit, widget line, notification, task, call, fact or notebook.

B2-ALL-06 Every new module builds from the public kit, API and docs alone; every gap a lane hit is a closed row in CONTRIBUTOR-GAPS.md.

Cross-module criteria, with the real modules in place of fixtures:

B2-INT-01 A public intake with a video consult, with intake, phone, phone-zoom and lawpay-docuseal installed, takes the fake card, writes the matter, books the event with a Zoom link, and makes the portal account.

B2-INT-02 A workflow triggered by that new matter creates its tasks and deadlines and generates its first letter through the documents module.

B2-INT-03 An estate plan package from the estate questionnaires generates, and its trust goes out for signature through lawpay-docuseal while its will shows wet ink only.

B2-INT-04 A discovery production numbers its exhibits, and the matter wiki cites those exhibit numbers.

B2-INT-05 A call recording filed by the phone module goes through Doc Tender, gets a transcript, and the matter wiki builds facts from it.
