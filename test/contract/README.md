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
| Publication rules | `unique`, `regexp`, and `linkContentType` of equivalent native and imported models with their scope across locales and content types, competing publications, released values, missing and draft targets, and an unchanged snapshot, version, sync delta, and event sequence after a rejection | Implemented |
| Integer notations | Decimals and exponents from raw Management writes and native seeds, equality, ranges, and ordering in Delivery and Preview, GraphQL results, inexact and out-of-range values, and rejected query operands | Implemented |
| Webhooks | Topic selection, event payloads, committed Delivery reads, redirect restrictions, and failed receivers | Implemented |
| Webhook retries | Recovery after 500 and 429, exhausted retries, a non-retryable 400, timeout, duplicate success, and reset between attempts | Implemented |
| Webhook definitions | Registration, topic and environment matching, deactivation, stale updates, deletion, queued events, reset, and rejected features | Implemented |
| Database file | First start, restart after edits, different seed, startup and runtime reset, upgrade of a v0.1.2 file with a subsequent synchronization, concurrent use, discarded webhook jobs and definitions, and default in-memory state | Implemented |
| Local controls | Event-specific wait, timeout, reset during delivery with failing readiness, and independent processes | Implemented |
| Contentful export import | Native and imported Delivery and Management reads, reset, inactive exported webhooks, and downloaded asset files with their locales, escaped names, database restart, and warnings for unusable files | Implemented |
| Contentful comparison | The comparator, permissions, cleanup, and full runs against a local stand-in for Contentful | Implemented |
| Editorial workflow | Two edit, publish, Webhook, unpublish, and reset cycles using both SDKs | Implemented |

## Opt-in comparison with Contentful

The offline tests confirm that Foliolet meets its own expectations. This command
runs the same scenarios against a local Foliolet process and a real Contentful
environment, and reports where they differ. It uses the pinned SDKs. CI and
`npm test` never contact Contentful.

Create an environment that you can delete afterwards, a Management API token
that can edit its content model and locales, and a Delivery API key that can
read it. Provide both tokens as environment variables, for example from a
password manager, and run this from the repository root after building Foliolet.

```sh
export FOLIOLET_COMPARE_MANAGEMENT_TOKEN FOLIOLET_COMPARE_DELIVERY_TOKEN
FOLIOLET_BIN="$PWD/foliolet" npm --prefix test/contract run compare -- \
  --allow-remote-writes=<space ID>/<environment ID>
```

The option selects the environment and permits writes to it. The command refuses
`master` and environments with an alias, and checks both tokens before the
first write.

| Exit code | Meaning |
| --- | --- |
| 0 | Every outcome matched |
| 1 | At least one mismatch, which the output describes |
| 2 | The comparison or its cleanup could not be completed |

### Remote resources

Each run creates two content types and ten entries whose IDs start with
`foliolet-compare-` and a random run ID. If no locale falls back directly to the
default locale, it also creates one, and the space must allow another locale. The
local process uses the same locales, content types, and IDs.

All queries that return entries are limited to these content types, so other
content does not affect the result. The command deletes only its own resources,
also after an error, Ctrl+C, or SIGTERM. If it cannot delete one, it prints the
name and exits with 2. A killed process leaves its resources behind.

### Scenarios and normalization

[scenarios.mjs](comparison/scenarios.mjs) covers default ordering and
pagination, locale fallback, invalid queries, and an edit, publish, and
unpublish cycle. It runs once with raw HTTP requests and once with the SDKs, and
the results are compared separately. Contentful can take a moment to deliver a
publication, so a Delivery read is repeated and only a lasting difference counts.

The [comparator](comparison/comparator.mjs) changes nothing except the following.
Order, status codes, error IDs, field values, and versions always count.

| Value | Handling |
| --- | --- |
| `createdAt`, `updatedAt`, `publishedAt`, and `firstPublishedAt` in `sys` | Must be present and valid, but can differ |
| `createdBy`, `updatedBy`, `publishedBy`, `fieldStatus`, `automationTags`, and `urn` in `sys` | Ignored, because Foliolet does not serve them |
| `metadata` with only empty lists | Ignored for the same reason |
| Error bodies | Only the error ID counts, not the message, details, or request ID |

A report names the path and both values. Remote strings that are not part of the
synthetic data appear as `<other string>`. The command never prints tokens,
headers, or whole responses, and stores no captures. Keep it that way when you
extend it, and add only sanitized synthetic examples to Git.
