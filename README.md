# Togavsu Google Voice and Meet

This module connects to the Togavsu core and, through HTTPS_PROXY, oauth2.googleapis.com, www.googleapis.com, meet.googleapis.com and admin.googleapis.com, plus workspaceevents.googleapis.com for optional Meet subscriptions and pubsub.googleapis.com for optional event pulling; click-to-call opens voice.google.com in your browser.

A Togavsu marketplace module (`phone-google`). Connects Google Meet and Google Voice to the phone module through `meetings.provider.v1` and `phone.provider.v1`.

The spec is [docs/SPEC.md](docs/SPEC.md), from section 11 of the Togavsu modules PRD, batch 2. Build rules are in [AGENTS.md](AGENTS.md).

## Layout

```
cmd/phone-google/     serve and package subcommands
package/              togavsu-module.yaml, pending.yaml, migrations
pages/                setup and health tabs
acceptance/           MOD-GOO criteria on pkg/modulekit/coretest
internal/googlefake/  local Google Calendar / Meet / Reports / Directory stand-in
```

## Build and test

```
gofmt -l .
go vet ./...
TOGAVSU_TEST_DATABASE_URL=… go test -race -timeout 0 ./...
go run github.com/CharitonMedia/togavsu/cmd/togavsu-module check -installable -strict package
```

CI builds the Dockerfile separately. Outside services are the local fake only; `GuardedClient` refuses Google production hosts (MOD-GOO-04).

License: Same as Togavsu; see LICENSE.

Runtime sign-in supports delegated service accounts and admin OAuth refresh tokens.
The setup tab lists the exact shared scope list. Production connects to fixed Google
API hosts; only the test harness can override them. Voice Reports availability is
probed automatically and a configurable worker captures all pages, retries durable
outbox and push rows, renews subscriptions and expires contract results after seven days.

Admins create or renew a Workspace Events subscription with
`POST /m/phone-google/api/subscription` after configuring its JSON target list, Pub/Sub topic and pull subscription. Each target
has a separate renewable subscription. Grant the Google identity Pub/Sub Subscriber access.
Every page and agent endpoint verifies a core context token. Capture and setup
operations require an admin; click-to-call requires a valid E.164 number.

Production Meet capture uses authenticated Pub/Sub pull, stores receipts by messageId,
acknowledges only stored messages and retries imports from storage. Push ingress fails
closed when its Google OIDC identity does not verify. The declared hook forwards
Authorization through the core with the approved webhooks:authorization scope. The worker keeps its
last valid interval through settings failures, overlaps Voice queries for late audit
activities and isolates permanent event delivery failures; health shows failed deliveries
and skipped unknown Voice activities. Only FILE_GENERATED transcripts are published,
with speakers resolved from participant resources.

Recording downloads require a successful service-principal read of the core's
modules.contract_call_max_bytes setting. Drive size metadata, base64 expansion and the
response envelope determine whether the recording fits before any bytes are downloaded.
An oversized recording returns too_large; a failed limit read returns unavailable.
Contract events use durable event ids and target the linked phone_consumer_id module
(default phone), carrying the exact service-contract envelope as the core payload.
See [CONTRIBUTOR-GAPS.md](CONTRIBUTOR-GAPS.md) and `package/pending.yaml`.
