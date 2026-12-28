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
`startFoliolet(t, { importFile })` for a Contentful export, or pass
`withoutSeed: true` to open an existing `databaseFile`. Use `request` for the raw HTTP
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
| Management entries | Space, environment, and content type lookups; create, read, update, and delete drafts; reject stale writes, and updates of entries, assets, and content types without a version | Implemented |
| Content types | Creation with both ID modes, activation, publication and reads through Delivery, Preview, and GraphQL, drafts without effect, paging, stale writes, unchanged state after a rejection, omitted, deleted, and renamed fields with their values, disabled fields, deactivation and deletion, restart, reset, and no Webhooks | Implemented |
| Management assets | Metadata edits, stale writes, publication through a linked entry, tombstones, reset, separate ID namespaces, rejected uploads, and no image requests | Implemented |
| Local asset files | URLs through both SDKs and a linked asset, HEAD, ranges, other origins, unlisted paths, edits, Webhook payloads, restart, reset, configured directory and address, and startup errors | Implemented |
| Asset URL references | Local file URLs in a Text field, and the opt-in comparison against a local stand-in | Implemented |
| Management lists | Paging through more than 100 entries, assets, and webhook definitions, content type filters, and rejected options | Implemented |
| Publishing | Publish, edit, republish, unpublish, observe individual and linked entries, and reject invalid transitions | Implemented |
| Field validation | Undeclared fields, types and limits of draft values, and the validations of equivalent native and imported models with inclusive limits, locales, a database restart, unchanged state after a rejection, and a corrected publication | Implemented |
| Publication rules | `unique`, `regexp`, and `linkContentType` of equivalent native and imported models with their scope across locales and content types, competing publications, released values, missing and draft targets, and an unchanged snapshot, version, sync delta, and event sequence after a rejection | Implemented |
| Integer notations | Decimals and exponents from raw Management writes and native seeds, equality, ranges, and ordering in Delivery and Preview, GraphQL results, inexact and out-of-range values, and rejected query operands | Implemented |
| Default values | Creation with both ID modes, locales and null, supplied and partly supplied fields, updates, seeded entries, a changed default, and a rejected publication of an invalid one | Implemented |
| Webhooks | Topic selection, event payloads, committed Delivery reads, redirect restrictions, and failed receivers | Implemented |
| Webhook retries | Recovery after 500 and 429, exhausted retries, a non-retryable 400, timeout, duplicate success, and reset between attempts | Implemented |
| Webhook signatures | `verifyRequest` of the official toolkit with non-ASCII bodies, query strings, changed parts, wrong and replaced secrets, retries, duplicates, and redirects, secret management, reset, restart, malformed secrets, and output without the secret | Implemented |
| Webhook definitions | Registration, topic and environment matching, deactivation, stale updates, deletion, queued events, reset, and rejected features | Implemented |
| Database file | First start, restart after edits, different seed, startup and runtime reset, upgrade of v0.1.2 and v0.1.4 files with a subsequent synchronization, concurrent use, discarded webhook jobs and definitions, and default in-memory state | Implemented |
| Database file without a seed | Edits through every API after a restart, rejected reset, unsuitable files and options that change nothing, unavailable and moved local asset files, and files from an earlier release | Implemented |
| Local controls | Event-specific wait, timeout, reset during delivery with failing readiness, and independent processes | Implemented |
| Contentful export import | Native and imported Delivery and Management reads, reset, inactive exported webhooks, and downloaded asset files with their locales, escaped names, database restart, and warnings for unusable files | Implemented |
| Contentful comparison | The comparator, permissions, and matches, mismatches, and cleanup of every scenario group against a local stand-in for Contentful | Implemented |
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
`master` and environments with an alias, and checks the tokens before the
first write.

| Exit code | Meaning |
| --- | --- |
| 0 | Every outcome matched |
| 1 | At least one mismatch, which the output describes |
| 2 | The comparison or its cleanup could not be completed |

### Scenario groups

Without another option, the command runs only the `entries` group. Select
others with a comma-separated list, for example
`--scenarios=entries,sync,graphql`.

| Group | Compares | Additional setup |
| --- | --- | --- |
| `entries` | Default ordering and pagination, locale fallback, invalid queries, an edit, publish, and unpublish cycle, and writes without a version | None |
| `preview` | Preview and Delivery next to each other through edits, publication of an entry and its linked entry, unpublication, and deletion, including a disabled field | Preview token |
| `sync` | The cache after an initial synchronization with several pages, after an edit, a publication, and an unpublication, and after recovering from an invalid token | None |
| `graphql` | Data and errors of queries with filters, locales, links, unresolved links, a disabled field, and invalid requests | None |
| `validation` | Rejected drafts and publications with the paths of their problems, and the draft, version, and published snapshot that remain | None |
| `defaults` | Drafts created without fields, with fields for only some locales, and with null, an update, and the publication of valid and invalid default values | None |
| `asset-urls` | Asset inclusion in Delivery collections with Text and Symbol fields, and an explicit Asset link as a control | Three synthetic image assets |
| `webhooks` | Topics and payloads of the events for each accepted Management write | Receiver, and a Management token that can manage Webhooks |

For `preview`, set `FOLIOLET_COMPARE_PREVIEW_TOKEN` to the Preview token of the
API key. The command checks it before the first write.

For `webhooks`, Contentful must be able to reach a receiver on your computer.
The command starts one on a loopback port and needs a public URL, for example of
a tunnel, that forwards requests with their path to this port.

```sh
export FOLIOLET_COMPARE_WEBHOOK_URL=https://<tunnel host> FOLIOLET_COMPARE_WEBHOOK_PORT=9000
FOLIOLET_BIN="$PWD/foliolet" npm --prefix test/contract run compare -- \
  --allow-remote-writes=<space ID>/<environment ID> --scenarios=webhooks
```

Before the first write, the command sends a test request to the URL and stops if
it does not arrive. The receiver accepts only random paths of the current run and
drops events for other entries. The tunnel can see the synthetic payloads.

### Asset URL references

[Issue #174](https://github.com/ykzts/foliolet/issues/174) reports one Contentful
entry whose Text field contained a scheme-relative Markdown image URL. Contentful
returned the asset in `includes.Asset` with `include=1` and `include=2`. The
disposable-environment comparison and result are tracked in
[issue #113](https://github.com/ykzts/foliolet/issues/113).

Foliolet follows explicit Asset links for inclusion. A URL in Text or Symbol
adds no asset, including a URL to a file Foliolet serves under `/files/`. Use an
Asset Link field when a local file's asset should appear in `includes.Asset`.

For `asset-urls`, upload and process two small synthetic images in the test
environment's default locale. Publish one and leave the other as a draft.
Prepare a third published synthetic image in another space. Set these variables
to the corresponding original file URLs from `images.ctfassets.net`, without
query parameters:

- `FOLIOLET_COMPARE_PUBLISHED_ASSET_URL`
- `FOLIOLET_COMPARE_DRAFT_ASSET_URL`
- `FOLIOLET_COMPARE_FOREIGN_ASSET_URL`

```sh
FOLIOLET_BIN="$PWD/foliolet" npm --prefix test/contract run compare -- \
  --allow-remote-writes=<space ID>/<environment ID> --scenarios=asset-urls
```

The scenario checks the two fixtures in the target environment before any write.
The foreign fixture is supplied by the tester. The runner uses its URL as text
and makes no requests to the other space or to the image CDN. All three fixtures
remain in place for repeat runs.

Each published test entry isolates one reference. For each field type the group
tests Markdown images, Markdown links, and bare URLs with HTTPS and with no
scheme, plus Markdown images with Images API parameters, an unpublished asset,
or an asset from another space. The raw and SDK views check each entry with
`include=0`, `include=1`, and `include=2`. The SDK view disables link resolution
so it can inspect the returned `includes` directly. The report compares entry
visibility, the included asset count, and whether the expected asset was
included. Wait for both same-space fixtures to reach their final state before
running, and repeat the scenario to confirm a difference.

### Remote resources

Each group creates one content type with up to five entries for raw requests,
and another one for the SDKs if they support the API. The `asset-urls` group
creates one entry per case (19 per view). The IDs start with
`foliolet-compare-` and a random run ID. The `webhooks` group also creates a
Webhook in the space, whose filters select the environment and the entries of the
run. If no locale falls back directly to the default locale, the command also
creates one, and the space must allow another locale. The local process uses the
same locales, content types, and IDs.

Other content does not affect the result, because queries that return entries are
limited to these content types. The exception is `sync`. Contentful reports
deletions only when all types are synchronized, so this group reads all published
content of the environment and drops everything else without reporting it.

The command deletes only its own resources, also after an error, Ctrl+C, or
SIGTERM. If it cannot delete one, it prints the name and exits with 2. A killed
process leaves its resources behind.

### Scenarios and normalization

[scenarios.mjs](comparison/scenarios.mjs) contains the `entries` group and runs the
[other groups](comparison/groups). A group runs once with raw HTTP requests and
once with the SDKs, and the results are compared separately. `graphql` has no
official SDK, and `webhooks` does not depend on the client, so both use only raw
requests. Contentful can take a moment to deliver a publication, so reads of
published content and drafts through Preview are repeated and only a lasting difference counts.

The [comparator](comparison/comparator.mjs) changes nothing except the following.
Order, status codes, error IDs, field values, and versions always count.

| Value | Handling |
| --- | --- |
| `createdAt`, `updatedAt`, `publishedAt`, `firstPublishedAt`, and `deletedAt` in `sys` | Must be present and valid, but can differ |
| `createdBy`, `updatedBy`, `publishedBy`, `deletedBy`, `fieldStatus`, `automationTags`, and `urn` in `sys` | Ignored, because Foliolet does not serve them |
| `metadata` with only empty lists | Ignored for the same reason |
| Error bodies | Only the error ID counts, not the message, details, or request ID |
| Problems of a rejected draft or publication | The path, the rule, and its `type`, `min`, `max`, and `expected` count, in any order |
| GraphQL `errors` | The path, the locations, and `extensions.contentful.code` count, in any order. They are compared together with the data |
| `includes` | Compared in any order. The `asset-urls` group compares the asset count and whether it includes the referenced asset |
| Synchronizations | The resulting cache counts, not hostnames, tokens, or the order and number of changes. Page boundaries can differ within the limit |
| Webhook deliveries | Can arrive at any time, in any order, and more than once. A missing or additional event counts |

A report names the path and both values. Remote strings that are not part of the
synthetic data appear as `<other string>`. The command never prints tokens,
headers, or whole responses, and stores no captures. Keep it that way when you
extend it, and add only sanitized synthetic examples to Git.
