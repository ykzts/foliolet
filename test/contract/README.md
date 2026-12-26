# Offline SDK contract tests

From the repository root, build Foliolet and install the pinned test dependencies.
Use the Node.js version in [.node-version](.node-version).

```sh
CGO_ENABLED=0 go build -o foliolet ./cmd/foliolet
npm --prefix test/contract ci --ignore-scripts --no-audit --no-fund
FOLIOLET_BIN="$PWD/foliolet" npm --prefix test/contract test
```

Each test starts a fresh process on a loopback address with an OS-assigned port,
waits for its readiness line, and registers cleanup before issuing requests.
The Delivery and Management clients use HTTP and dummy tokens. CI runs the
suite in a network namespace with only the loopback interface enabled.

Add endpoint tests alongside [smoke.test.mjs](smoke.test.mjs). Use
`startFoliolet(t, { seedDirectory })` for a native fixture or
`startFoliolet(t, { importFile })` for a Contentful export, `request` for the raw HTTP
response, and `createClients` for the SDK clients. Pass `preview: true` to also
serve drafts, and create a second Delivery client with the returned `previewURL`. Use `assertContractEqual`
with an explicit projection when the raw and SDK representations differ.

## Coverage

| Area | Representative cases | Status |
| --- | --- | --- |
| Process lifecycle | Readiness, health response, and graceful termination | Implemented |
| Local SDK connection | Raw HTTP and both SDKs receive the same status for an unknown space | Implemented |
| Delivery reads | Published entries and assets, empty collections, missing resources, and unpublished edits | Implemented |
| Filtering and pagination | Localized field filters, exclusions, array fields, linked entry IDs and published target fields, combined queries, ordering, totals, page boundaries, and invalid options | Implemented |
| Locales | Explicit and default locales, per-field fallback, fields that are not localized, all locales, and unpublished translations | Implemented |
| Links | Shared and cyclic links, resolution depth, locale selection, and SDK modifiers for unresolved links | Implemented |
| Synchronization | Cache rebuilt over several pages, empty and paged deltas, deletions, type filters, changes between pages, and recovery from tokens that are invalid after a reset or restart | Implemented |
| Browser access | Cross-origin reads, errors, preflights for the headers that the Delivery SDK sends, and no access to other APIs | Implemented |
| Preview | Creation, draft edits, publication, unpublication, deletion, and reset next to Delivery, linked drafts and assets, locales, filters, ordering, paging, local files, no Webhooks, and rejected sites | Implemented |
| Management entries | Space, environment, and content type lookups; create, read, update, and delete drafts; reject stale writes | Implemented |
| Management assets | Metadata edits, stale writes, publication through a linked entry, tombstones, reset, separate ID namespaces, rejected uploads, and no image requests | Implemented |
| Local asset files | URLs through both SDKs and a linked asset, HEAD, ranges, other origins, unlisted paths, edits, Webhook payloads, restart, reset, configured directory and address, and startup errors | Implemented |
| Management lists | Paging through more than 100 entries, assets, and webhook definitions, content type filters, and rejected options | Implemented |
| Publishing | Publish, edit, republish, unpublish, observe individual and linked entries, and reject invalid transitions | Implemented |
| Field validation | Undeclared fields, types and limits of draft values, and the validations of equivalent native and imported models with inclusive limits, locales, a database restart, unchanged state after a rejection, and a corrected publication | Implemented |
| Webhooks | Topic selection, event payloads, committed Delivery reads, redirect restrictions, and failed receivers | Implemented |
| Webhook retries | Recovery after 500 and 429, exhausted retries, a non-retryable 400, timeout, duplicate success, and reset between attempts | Implemented |
| Webhook definitions | Registration, topic and environment matching, deactivation, stale updates, deletion, queued events, reset, and rejected features | Implemented |
| Database file | First start, restart after edits, different seed, startup and runtime reset, concurrent use, discarded webhook jobs and definitions, and default in-memory state | Implemented |
| Local controls | Event-specific wait, timeout, reset during delivery with failing readiness, and independent processes | Implemented |
| Contentful export import | Native and imported Delivery and Management reads, reset, inactive exported webhooks, and downloaded asset files with their locales, escaped names, database restart, and warnings for unusable files | Implemented |
| Editorial workflow | Two edit, publish, Webhook, unpublish, and reset cycles using both SDKs | Implemented |

## Opt-in comparison with Contentful

Use a disposable Contentful space and environment with the same synthetic
content model, IDs, locales, and publication states as the local fixture.
Run the comparison separately from this offline suite, using the same pinned
SDKs from this directory and credentials supplied through environment variables
to the local comparison script. Run the same operations against the disposable
environment and Foliolet and compare raw responses and SDK objects separately.

Normalize only fields known to vary, such as timestamps generated during a
publish operation. Preserve IDs, locale values, ordering, status codes, and
version transitions when those are part of the scenario. Keep credentials and
raw captures out of Git, and retain only sanitized synthetic examples.
