# Foliolet

Foliolet is an independent local emulator for Contentful workflows.

## Install a release

GitHub Releases provides standalone archives for Linux, macOS, and Windows on
amd64 and arm64. Download the archive for your platform and `SHA256SUMS`,
then compare the archive's SHA-256 checksum with its entry in the file.
Use `sha256sum` on Linux, `shasum -a 256` on macOS, or
`Get-FileHash -Algorithm SHA256` in PowerShell. [GitHub Releases](https://github.com/ykzts/foliolet/releases)

Extract the archive and, from an unpacked source checkout, run the binary with
the populated fixture. Use `foliolet.exe` on Windows.

```sh
/path/to/foliolet serve --seed testdata/seeds/populated
curl --fail http://127.0.0.1:8080/healthz
```

Each archive includes the Apache-2.0 license and third-party notices.
`foliolet licenses` prints the third-party notices embedded in the release
binary.

The OCI image supports Linux amd64 and arm64. Set `FOLIOLET_VERSION` to the
release version without the leading `v`, such as `1.2.3` for the release
`v1.2.3`, then run the image from the repository root.

```sh
docker run --rm --read-only -p 127.0.0.1:8080:8080 \
  --mount "type=bind,source=$PWD/testdata/seeds/populated,target=/seed,readonly" \
  "ghcr.io/ykzts/foliolet:$FOLIOLET_VERSION"
curl --fail http://127.0.0.1:8080/healthz
```

Each release publishes these image tags.

| Tag | Example | Image |
| --- | --- | --- |
| Exact version | `1.2.3` | This release |
| Minor version | `1.2` | Newest release of this minor version |
| `latest` | `latest` | Newest release |

Use the exact version where results must be reproducible, such as in CI. The
other tags move to newer releases, and `latest` can move to one with breaking
changes. There is no tag for a major version. Prereleases only have an exact
version tag. Releases up to `v0.1.4` only have an exact version tag that
includes the `v`.

The image runs as user and group `65532`. The mounted seed must be readable to
that user. The default container command listens on `0.0.0.0:8080`. To use
another port, pass `serve --seed /seed --addr 0.0.0.0:<port>` after the image,
change the published container port to match, and
[adjust the health check](#container-health-check).

The [test controls](#local-test-controls) reject requests through a published
port by default, because they do not reach the container from a loopback
address. Pass `--allow-external-controls` to use them.

```sh
docker run --rm --read-only -p 127.0.0.1:8080:8080 \
  --mount "type=bind,source=$PWD/testdata/seeds/populated,target=/seed,readonly" \
  "ghcr.io/ykzts/foliolet:$FOLIOLET_VERSION" \
  serve --seed /seed --addr 0.0.0.0:8080 --allow-external-controls
curl -X POST -H 'X-Foliolet-Control: reset' http://127.0.0.1:8080/__foliolet/reset
```

[Local asset files](#local-asset-files) in the `files` directory of the mounted
seed need no further options. Their URLs use the published port because they
follow the address that the client requested.

To [preview drafts](#preview-api), also publish the port of the preview address.

For a Webhook receiver on the Docker host, configure a subscription to
`http://host.docker.internal:9000`. On Linux, pass
`--add-host=host.docker.internal:host-gateway` to Docker. Bind the receiver to
an interface reachable from the container and mount the subscription file
read-only. Pass `serve --seed /seed --addr 0.0.0.0:8080 --webhooks /webhooks.json
--allow-external-webhooks` after the image. For HTTPS receivers, mount a
trusted CA bundle and set `SSL_CERT_FILE` to its path inside the container.

## Run locally

Use the Go version specified by the `go` directive in [go.mod](go.mod) or later.
From the repository root, build Foliolet and start it with a seed directory.

```sh
CGO_ENABLED=0 go build -o foliolet ./cmd/foliolet
./foliolet serve --seed testdata/seeds/populated
```

The server listens on `127.0.0.1:8080` by default. Use `--addr 127.0.0.1:0`
to let the OS assign a free port. Each process imports the selected seed into
its own in-memory SQLite database before reporting readiness. Restarting the
process reloads the seed unless a [database file](#keep-state-across-restarts)
is configured. After initialization and binding, the process writes
one line to stdout, for example `FOLIOLET_ADDR=127.0.0.1:49152`. With a
[preview address](#preview-api), a line with `FOLIOLET_PREVIEW_ADDR` precedes it.
Send SIGINT or SIGTERM to shut down gracefully. [Health checks](#health-checks)
report the state of a running process.

## Keep state across restarts

Pass `--database <path>` to keep Management API edits and publications in a
SQLite file. Omit it in CI so that every process starts from the seed.

```sh
./foliolet serve --seed testdata/seeds/populated --database foliolet.db
```

The first start creates the file and imports the seed once. Later starts keep
the stored drafts, published versions, and version numbers, including those of
[content types](#content-types). Foliolet only reads
the seed files. The directory of the database must exist and be writable.

Later starts [do not need the seed](#start-without-the-seed). If you pass
`--seed` or `--import`, it must be the same as before. The file records a digest
of the validated seed and a schema version. JSON formatting, object key order,
and moving resources between seed files do not change the digest. Neither do the
contents of [local asset files](#local-asset-files). For an export, changes to
`--asset-files` or to which [downloaded files](#downloaded-asset-files) are
usable do change it. Startup fails and leaves the file unchanged in these cases.
If the only difference is newly supported export field omissions,
[upgrade the imported database](#upgrade-an-imported-database-with-omitted-fields).

| File | With `--reset-database` |
| --- | --- |
| Created from a seed with different content, space, or environment | Replaced with the current seed |
| Created with [another schema version](#upgrade-with-a-database-file) | Replaced with the current seed |
| Not created by Foliolet | Startup still fails |
| In use by another process | Startup still fails |

To keep the contents of a file from v0.1.2 or earlier,
[upgrade it](#upgrade-with-a-database-file) instead.

The digest includes the [validations](#custom-validations) of the content types.
A file created from an export by a version that ignored them therefore needs
`--reset-database` once, or the export without them.

Add `--reset-database` to a single start to discard the stored state and
initialize the file from the seed again. This deletes all stored drafts and
publications and invalidates [sync tokens](#synchronization). It cannot be
undone. The [reset control](#local-test-controls) also replaces the contents of
the file with the startup seed, if the process has one.

Webhook jobs and delivery history last for one process. Queued events,
scheduled retries, and remaining duplicates are dropped when the process stops
and are never sent after a restart. Reopening the file clears the event and
delivery history, and earlier event IDs return HTTP 404. Publish again to send
a new event for content that is already stored.

Webhook definitions also last for one process. Every start uses the current
`--webhooks` file, which can differ from the previous one, and discards the
definitions and changes made through the Management API. Run setup scripts
again after a restart. The [signing secret](#request-signatures) is handled in
the same way and is never written to the file.

### Start without the seed

Once the file exists, you can omit `--seed` and `--import`.

```sh
./foliolet serve --database foliolet.db
```

The process takes the space, environment, locales, content types, entries, and
assets from the file. Everything else works as described above, and you can pass
the seed again on a later start.

These cases still require `--seed` or `--import`. Startup fails without it, and
neither creates nor changes a file.

- The file does not exist or is empty.
- You pass `--reset-database` or `--upgrade-database`.
- The file has [another schema version](#upgrade-with-a-database-file).

Without a seed, some features differ.

| Feature | Without a seed |
| --- | --- |
| Seed check | Foliolet does not notice that the seed has changed since the first start |
| [Reset control](#local-test-controls) | Returns HTTP 501 and changes nothing |
| [Local asset files](#local-asset-files) | Need `--asset-files`, for example with the `files` directory of the seed or the `exportDir` of the export |

The file stores the names of the local asset files, but not their contents. If a
file is unavailable, Foliolet still starts and writes a warning with its URL path
to stderr. The API returns the same URL as before, and a request to it returns
HTTP 404. Startup fails if the directory of `--asset-files` cannot be opened.

### Upgrade with a database file

A release opens only files with its own schema version, even if the seed is the
same.

| Release | Schema version |
| --- | --- |
| `v0.1.0` to `v0.1.2` | 2 |
| `v0.1.3` and `v0.1.4` | 3 |
| Later than `v0.1.4` | 4 |

This affects you only if you pass `--database` with a file from a release with
another schema version. Without `--database`, every process starts from the seed
in memory, so there is no file to upgrade.

If the versions differ, startup fails with an error like this and leaves the
file unchanged.

```text
the database uses schema version 3, but this build requires version 4; back up the file and pass --upgrade-database to keep its contents, or pass --reset-database to replace them
```

Releases after `v0.1.4` can upgrade a file from schema version 2 or 3 to 4.
`v0.1.4` can only upgrade version 2 to 3, and `v0.1.3` cannot upgrade a file. No
other schema version can be upgraded.

1. Stop the process that uses the file.
2. Back up the file. If the last process was killed, `foliolet.db-journal` can
   exist next to it. Copy it as well, to `foliolet-backup.db-journal`.

   ```sh
   cp foliolet.db foliolet-backup.db
   ```

3. Add `--upgrade-database` to a single start with the original seed or export.

   ```sh
   ./foliolet serve --seed testdata/seeds/populated --database foliolet.db --upgrade-database
   ```

The upgrade keeps drafts, published versions, version numbers, and publication
history. The content types come from the seed, because earlier releases could not
change them. Sync tokens stay valid for a file with schema version 3. Version 2
had no synchronization, so the first one returns the published entries and
assets, and does not report resources that were unpublished before the upgrade.
As on every start, Webhook definitions come from `--webhooks`, and the event and
delivery history is cleared.

Later starts need no option. `--upgrade-database` has no effect on a file that is
already upgraded, and creates a file that does not exist. It also supports
[imported field omissions](#upgrade-an-imported-database-with-omitted-fields)
without a schema version change.

The upgrade is a single transaction. If it fails or the process is killed, the
file keeps its previous contents. Start again with the same command, or run the
file with the earlier release. Earlier releases reject an upgraded file, so
restore the backup to go back after a successful upgrade.

If the seed digest does not match, startup fails and names the space and
environment. Foliolet does not merge a changed seed with the stored edits, so
restore the original seed. `v0.1.2` and earlier ignored the `validations` of an
export. To keep edits based on such an export, remove every `validations`
property of its content types from a copy, and pass that copy on this and every
later start. The validations are then not enforced.

If you do not upgrade the file, choose one of these options.

- To start again from the seed, keep the original file and pass a path that does
  not exist yet. The new file does not contain your edits.
- To continue with the stored edits, run the original file with the binary or
  image of a release that has the same schema version. Pass the same seed as
  before.
- To discard the stored edits, pass `--reset-database`. It replaces the contents
  of the file with the seed and cannot be combined with `--upgrade-database`.

## Run the editorial example

Follow the [Go build prerequisite](#run-locally) and use the Node.js version
in [test/contract/.node-version](test/contract/.node-version). Run these commands
from the repository root.

```sh
CGO_ENABLED=0 go build -o foliolet ./cmd/foliolet
npm --prefix test/contract ci --ignore-scripts --no-audit --no-fund
FOLIOLET_BIN="$PWD/foliolet" npm --prefix test/contract test -- editorial.test.mjs
```

The example starts Foliolet and an HTTP Webhook receiver on ephemeral loopback
ports. Its [seed manifest](testdata/seeds/editorial/seed.json) defines an
article linked to an author and image metadata. The example edits a draft,
publishes it, reads the new title through Delivery from inside the receiver,
unpublishes it, and resets. It runs the sequence twice against one process.

To inspect that seed separately, run
`./foliolet serve --seed testdata/seeds/editorial --addr 127.0.0.1:8080`.
For either official JavaScript SDK, use `host: "127.0.0.1:8080"`,
`insecure: true`, and a dummy `accessToken`. Use space `editorial` and
environment `main`.

| Area | Local support |
| --- | --- |
| Delivery | Published entries, asset metadata and local asset files, locale fallback, includes, filters, field selection, pagination and synchronization |
| GraphQL | Published entry and asset queries, drafts on the preview address, linked resources, Rich Text, filters, ordering and pagination |
| Preview | Drafts of the same resources on a separate address, if enabled |
| Management | Space and environment lookups, content types, entry and asset metadata drafts, version checks, publish and unpublish |
| Webhooks | Entry and asset subscriptions from a file or the Management API, optional signatures, retries, and duplicates, and outcome checks |
| Test controls | Event-specific wait and reset to the startup seed |

Foliolet uses dummy tokens, one seeded environment per process, and in-memory
state by default. The asset URLs of the example are fixture metadata. The example
requires only local HTTP and does not fetch image bytes.

## Measure performance

The opt-in [benchmark](test/benchmark/README.md) generates seeds of up to 10,000
entries and measures startup, reset, memory, reads, and publication with one
and several processes. Its first baseline can help to choose a seed size and
a worker count.

## Delivery API

Read published entries and assets under `/spaces/<space>/environments/<environment>`.
The shorthand `/spaces/<space>` uses the environment selected by the seed.
Choose a locale with `locale=<code>`, or omit it to use the default locale.
Missing published translations follow the configured fallback chain per field.
Entry fields that their content type does not mark as `localized` always return
the default locale's value, even when the requested locale has no fallback.
An explicit empty string, null, zero, or false is returned as supplied.
`locale=*` returns the stored publication's locale maps. As
[announced by Contentful](https://www.contentful.com/developers/api-changes/actively-omit-non-default-locales-values-of-unlocalized-fields/),
an entry field that is not localized keeps only the default locale's value and
is left out if it has none. Links in the omitted values are not resolved.
Asset fields keep every stored locale. Asset reads return file metadata.

Entry collections accept an exact `sys.id` filter, which the JavaScript SDK
uses for `getEntry`. They include linked published resources one level deep by
default. Use `include` with an integer from 0 to 10 to set the depth.
The response keeps links in the fields and reports missing or unpublished
targets as `notResolvable` errors. Local clients can send dummy credentials in
the header or in `access_token`.

Entry collections can be narrowed with `content_type`. To filter or order by
a declared entry field, specify its content type and use `fields.<id>`.
These operators are available:

| Fields | Operators |
| --- | --- |
| Symbol | equality, `[ne]`, `[in]`, `[nin]`, `[exists]`, `[match]` |
| Boolean | equality, `[ne]`, `[in]`, `[nin]`, `[exists]` |
| Integer, Number, Date | those of Boolean, `[lt]`, `[lte]`, `[gt]`, `[gte]` |
| Text | `[exists]`, `[match]` |
| Array of Symbol | equality, `[ne]`, `[in]`, `[nin]`, `[all]`, `[exists]` |
| Other fields, including links and arrays of links | `[exists]` |
| `sys.id` | equality, `[ne]`, `[in]`, `[nin]`, `[exists]` |
| `sys.createdAt`, `sys.updatedAt`, `sys.revision` | the above, `[lt]`, `[lte]`, `[gt]`, `[gte]` |

Entry and asset collections support the system fields without `content_type`.
`[in]`, `[nin]`, and `[all]` take a comma-separated list without empty values,
and `[exists]` takes `true` or `false`. For example:

| Query | Matches |
| --- | --- |
| `sys.id[ne]=intro` | Every entry or asset except `intro` |
| `sys.id[nin]=intro,about` | Every entry or asset except these two |
| `content_type=article&fields.tags=go` | Articles tagged `go` |
| `content_type=article&fields.tags[ne]=go` | Articles not tagged `go` |
| `content_type=article&fields.tags[in]=go,web` | Articles with at least one of the tags |
| `content_type=article&fields.tags[all]=go,web` | Articles with both tags |
| `content_type=article&fields.tags[nin]=go,web` | Articles with at least one tag other than these two |

As in [Contentful](https://www.contentful.com/developers/docs/references/content-delivery-api/search-parameters/),
`[nin]` on an array needs only one item outside the list, so an article tagged
`go` and `news` matches the last query. An empty array does not match it.
`[ne]` and `[nin]` also match entries whose field is missing or `null`. Add an
`[exists]=true` filter to leave out entries without the field.

Field comparisons use the values that the selected locale returns. When
requesting `locale=*`, comparisons use the default locale.
[Full-text search](#full-text-search-on-a-field) describes `[match]`.

Entry collections can filter by a single Entry link on the source content
type. Use `fields.<link>.sys.id` to compare the ID stored in the link. It
supports the same operators as `sys.id` and can match a link to a missing or
unpublished entry.

| Query | Matches |
| --- | --- |
| `content_type=article&fields.author.sys.id=ada` | Articles linked to the entry with ID `ada` |
| `content_type=article&fields.author.sys.contentType.sys.id=author&fields.author.fields.slug=ada` | Articles linked to a published `author` entry whose slug is `ada` |

To search fields of a linked entry, specify its content type with
`fields.<link>.sys.contentType.sys.id=<type>` using equality. Apply the
operators listed above for each target field's type. A query can search up to
two distinct reference fields and combine multiple target filters on each.
Direct link ID filters do not count toward this limit. Both the link and
target fields use the requested locale and its fallback. A missing or
unpublished target fails a reference search even when the target filter uses
`[ne]`, `[nin]`, or `[exists]=false`. The [Preview API](#preview-api) compares
the drafts of the targets instead, whether they are published or not.

Arrays of links, Asset links, paths through multiple links, and ordering by
linked properties return `400 InvalidQuery`. Reference matching works with
`include=0` and with selections that omit the link. The collection's `total`
counts the matches before paging.

A stored Integer can have any JSON notation of a number without a fraction, so
`1`, `1.0`, and `1e0` are the same value in filters and sort orders. Responses
return the stored notation unchanged. Integers in queries are plain digits with
an optional sign.

Dates in fields and queries are ISO 8601 and can omit the time, the seconds, or
the zone, as in `2024-01-01`, `2024-01-01T10:00`, and `2024-01-01T10:00+09:00`.
As in [Contentful](https://www.contentful.com/developers/docs/references/content-management-api/overview/),
a missing zone means UTC. A missing time means midnight, so `2024-01-01` equals
`2024-01-01T00:00:00Z` and does not match the rest of that day. Responses return
the stored string unchanged. Encode `+` as `%2B` in query strings.

By default, entry and asset collections sort by `sys.updatedAt` descending and
then by `sys.id` ascending before pagination. This timestamp comes from the
published snapshot, so a draft edit affects the order only after publication.
Set `order=sys.id` to sort by ID alone.

Set `order` to a comma-separated list of system fields and declared Symbol,
Boolean, Integer, Number, or Date fields. Prefix a key with `-` for descending
order. Missing sort values come last, and ID breaks ties.
Value filters other than `[match]` and sort keys on Text fields return
`400 InvalidQuery`, even on queries with no matching entries.

`skip` defaults to 0 and `limit` defaults to 100, with a maximum of 1000.
The collection's `total` counts matches before paging. Unsupported options
and operators return an error.

Set `select` to a comma-separated list of up to 100 properties to limit what
the items of a collection contain. Use `sys` or `fields` for the whole object,
or a single property such as `sys.id` or `fields.title`. Deeper paths such as
`fields.title.en-US` are invalid. Entry collections also need `content_type`.
`sys` or `fields` is left out of an item that has none of its selected
properties. Only links in selected fields add resources to `includes`, and those
resources are returned in full. Filters and `order` can use fields that are not
selected. An unknown property returns `400 InvalidQuery`, and so does
`metadata`, which Foliolet does not serve.
As in [Contentful](https://www.contentful.com/developers/docs/references/content-delivery-api/search-parameters/),
reads of a single entry or asset ignore `select`.

### Full-text search on a field

Add `[match]` to a Symbol or Text field to search its words, as in
`content_type=article&fields.title[match]=content`. The operator also works on
the fields of a [linked entry](#delivery-api). It follows
[Contentful's rules](https://www.contentful.com/developers/docs/references/content-delivery-api/search-parameters/).

- Every search term must start a word of the field, in any order. `cat` finds
  "Cats" and "caterpillar" but not "concatenate".
- A phrase in double quotes finds the same whole words side by side.
  `"my cat"` does not find "my caterpillar" or "cat, my". Phrases and other
  terms can be combined, as in `"my cat" summer`.
- Case does not matter. Terms with fewer than two characters are ignored.

Only the requested field counts, in the locale and fallback that other filters
use. An entry without a value in the field does not match. Search takes place
before `total` and paging, and the field does not have to be in `select`.

Words are runs of letters and digits, separated by white space, punctuation, or
symbols. Foliolet does not reproduce Contentful's own tokenization, which can
differ in these cases:

- A term with punctuation inside, such as `lo-master` or a part of a URL, needs
  its words side by side. Only the last one can be the start of a longer word.
- Text without spaces, as in Japanese, is one word up to the next punctuation
  mark. `コンテンツ` finds 「コンテンツ管理」, but `管理` does not. There is no
  dictionary, so inflected forms, accents, kana types, and character widths all
  count as different.
- A double quote without a counterpart is punctuation.
- A search without any term of two or more characters returns
  `400 InvalidQuery`.

`[match]` returns `400 InvalidQuery` for other fields, including Rich Text and
arrays, and for system fields. The global `query` search over all fields is not
supported and returns the same error.

### Synchronization

`GET /spaces/<space>/environments/<environment>/sync` and its shorthand
`/spaces/<space>/sync` let a client build a local cache and then read only the
changes. The official Delivery SDK follows the pages itself.

```js
const initial = await client.sync({ initial: true });
// Store initial.entries and initial.assets, and keep the token.
const delta = await client.sync({ nextSyncToken: initial.nextSyncToken });
// Store delta.entries and delta.assets. Remove delta.deletedEntries and
// delta.deletedAssets from the cache, and keep delta.nextSyncToken.
```

Raw HTTP clients request `nextPageUrl` until a page has a `nextSyncUrl`, and
request that URL later for the changes. These links use the address and the path
of the current request.

```sh
curl 'http://127.0.0.1:8080/spaces/fixtures/sync?initial=true&limit=100'
```

| Option | Value |
| --- | --- |
| `initial` | `true` to start without a token |
| `limit` | Maximum number of items per page, from 1 to 1000. Defaults to 100 |
| `type` | `all` (default), `Entry`, `Asset`, `Deletion`, `DeletedEntry`, or `DeletedAsset` |
| `content_type` | ID of an activated content type. Requires `type=Entry`, which the SDK adds |
| `sync_token` | Token from a link. It keeps the other options, so it cannot be combined with them |

Entries and assets always contain the locale maps that `locale=*` returns, and
links are not included as separate resources. `locale` is not supported.
A delta contains each resource whose published view changed, once and in its
latest state. Publishing again returns the resource even if its fields are the
same. Unpublishing returns a `DeletedEntry` or `DeletedAsset` with only `sys`.
Draft edits and the deletion of a resource that is already unpublished are not
changes. A resource that was published and unpublished since the last
synchronization also appears as deleted, so ignore unknown IDs.

An initial synchronization leaves out earlier deletions unless `type` selects
them. With `type=Entry` or `type=Asset`, deltas do not report deletions either.

The pages of a synchronization cover the changes committed before its first page.
A resource that changes while a client reads the pages can be missing from the
remaining ones, and its latest state arrives with the next synchronization. To
get it, request the `nextSyncUrl` once more.

Tokens do not expire, but a [reset](#local-test-controls) invalidates them.
So does a restart, unless a [database file](#keep-state-across-restarts) keeps the
state. An invalid token returns `400 InvalidQuery`. Discard the cache then and
start again with `initial=true`. The SDK reports the status of this error as
`error.response.status`.

### Browser applications

Client-side code on any origin can read entries, assets, and sync pages, for
example with the official Delivery SDK on a development server at
`http://localhost:3000`.
Every response to these reads, including an error, allows all origins. Preflight
requests succeed for `GET` and `HEAD` with the headers that the SDK uses:
`Authorization`, `Content-Type`, `X-Contentful-User-Agent`,
`X-Contentful-Locale-Based-Publishing`, and `X-Contentful-Resource-Resolution`.
Browsers block requests with other custom headers.

Foliolet does not check tokens, so any site open in a browser that can reach
the server can read the published content. The [Preview API](#preview-api) only
allows pages that run locally. The [Management API](#management-api)
and the [test controls](#local-test-controls) do not send CORS headers.

## Preview API

Pass `--preview-addr <host:port>` to read drafts before publication, like with
the [Content Preview API](https://www.contentful.com/developers/docs/references/content-preview-api/overview/).
Foliolet then listens on a second address that serves entries and assets from
their latest drafts. It is off by default, and the address of the Delivery API
never returns drafts to Delivery clients.

```sh
./foliolet serve --seed testdata/seeds/unpublished-edits --preview-addr 127.0.0.1:8081
```

The official Delivery SDK selects Preview by its `host`, as it does with
`preview.contentful.com`. Any `accessToken` works.

```js
import { createClient } from "contentful";

const connection = { space: "fixtures", environment: "main", accessToken: "local", insecure: true };
const delivery = createClient({ ...connection, host: "127.0.0.1:8080" });
const preview = createClient({ ...connection, host: "127.0.0.1:8081" });

(await delivery.getEntry("intro")).fields.title; // "Original title"
(await preview.getEntry("intro")).fields.title; // "Edited title"
```

Port 0 selects a free port, which the `FOLIOLET_PREVIEW_ADDR` line on stdout
reports. In a container, listen on all interfaces and publish both ports.

```sh
docker run --rm --read-only -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 \
  --mount "type=bind,source=$PWD/testdata/seeds/populated,target=/seed,readonly" \
  "ghcr.io/ykzts/foliolet:$FOLIOLET_VERSION" \
  serve --seed /seed --addr 0.0.0.0:8080 --preview-addr 0.0.0.0:8081
```

The paths and the query options are those of the [Delivery API](#delivery-api),
except for [synchronization](#synchronization), which Preview does not support.
Links, locale fallback, filters, ordering, and paging use the drafts. The same
address also answers [GraphQL queries for drafts](#graphql-previews).

| | Delivery | Preview |
| --- | --- | --- |
| Resources | Published | All, including drafts and unpublished resources |
| Fields and links | Last publication | Latest draft, which can lack required fields |
| `sys.createdAt` | First publication | Creation of the resource |
| `sys.updatedAt` | Last publication | Last change, including edits, publishing, and unpublishing |
| `sys.revision` | Number of publications | The same number, and 0 before the first one |
| `sys.publishedVersion` | Always present | Left out while the resource is not published |
| Web pages | Any origin | Loopback origins, or the same host and port |

Preview returns `403 AccessDenied` for other origins and for a `Host` header that
the [Management API](#management-api) does not accept. `--allow-host` applies to
both. Preview does not check tokens, so keep its port on a trusted network.

Preview only reads. Its requests do not publish anything, change versions, or
send Webhooks. The Management API, the [test controls](#local-test-controls),
and the [health checks](#health-checks) are not available on its address.
[Local asset files](#local-asset-files) are, and their URLs use the preview
address unless `--public-url` is set. Content source maps and Timeline Preview
are not supported.

## GraphQL Content API

Query the same published data as Delivery at `/content/v1/spaces/<space>` or
`/content/v1/spaces/<space>/environments/<environment>`. The shorter route
uses the seed's environment. Send `query`, `variables`, and `operationName` in
a JSON POST body or as GET parameters, with `variables` encoded as a JSON
object. Local clients can use dummy access tokens as with Delivery.

Run the example model with `foliolet serve --seed testdata/seeds/graphql`.
The following named query looks up a localized page of featured articles.
The seed's two featured publications both count toward `total`.

```sh
graphql=http://127.0.0.1:8080/content/v1/spaces/fixtures
curl -sS "$graphql" -H 'Content-Type: application/json' --data-binary @- <<'JSON'
{
  "operationName": "List",
  "variables": {"locale": "en-GB", "limit": 1, "featured": true},
  "query": "query List($locale: String!, $limit: Int!, $featured: Boolean!) { articleCollection(locale: $locale, where: { featured: $featured }, order: rank_DESC, limit: $limit) { total skip limit items { sys { id } title author { name } hero { url } } } }"
}
JSON
```

The detail query requests `second`, whose author does not exist yet. The response
has the title, `null` for `author`, and an [error for the link](#partial-graphql-responses).

```sh
curl -sS "$graphql/environments/main" -H 'Content-Type: application/json' --data-binary @- <<'JSON'
{
  "operationName": "Detail",
  "variables": {"id": "second"},
  "query": "query Detail($id: String!) { article(id: $id) { sys { id } title author { name } } }"
}
JSON
```

Create and publish the missing author through Management, then rerun the
detail query. The draft leaves `author` at `null` until publication, when
`author.name` becomes `Ada` and the error disappears. The
[reset control](#local-test-controls) restores the missing-link response. The
commands use `jq` to extract the draft version.

```sh
author=http://127.0.0.1:8080/spaces/fixtures/environments/main/entries/missing
version=$(curl -fsS -X PUT "$author" \
  -H 'Content-Type: application/vnd.contentful.management.v1+json' \
  -H 'X-Contentful-Content-Type: author' \
  -d '{"fields":{"name":{"en-US":"Ada"}}}' | jq -r '.sys.version')
curl -fsS -X PUT "$author/published" \
  -H 'Content-Type: application/vnd.contentful.management.v1+json' \
  -H "X-Contentful-Version: $version"
```

Array fields of the same model list an article's tags, related articles and
image gallery. The links to `missing` and to the drafts leave `null` in their
positions and add an [error](#partial-graphql-responses) each.

```sh
curl -sS "$graphql" -H 'Content-Type: application/json' --data-binary @- <<'JSON'
{
  "query": "{ article(id: \"intro\") { tags relatedCollection(limit: 4) { total items { title } } galleryCollection { items { title url } } } }"
}
JSON
```

An unknown field yields a GraphQL `errors` array. Try this selection against
the same model.

```sh
curl -sS --get "$graphql" --data-urlencode 'query={ article(id: "second") { unknownField } }'
```

### Partial GraphQL responses

A broken link does not fail the query. The response keeps status 200 and the
available `data`, sets the link field to `null`, and adds one item to `errors` for
each affected position. The detail query above returns this error.

```json
{
  "message": "Query execution error. Link to entry 'missing' on field 'author' within type 'Article' cannot be resolved (linking entry 'second')",
  "path": ["article", "author"],
  "locations": [{"line": 1, "column": 66}],
  "extensions": {
    "contentful": {
      "code": "UNRESOLVABLE_LINK",
      "details": {
        "type": "Article",
        "field": "author",
        "linkType": "Entry",
        "linkId": "missing",
        "linkingEntryId": "second"
      }
    }
  }
}
```

| Link field | `errors` item with the path of the field |
| --- | --- |
| Not set, or `null` in the selected locale | None |
| Target missing or not published, unless [`preview`](#graphql-previews) selects its draft | `UNRESOLVABLE_LINK` |
| Target found, but not one of the types in `linkContentType` | `UNEXPECTED_LINKED_CONTENT_TYPE` |

To tell an unset field from a broken reference, look for an error whose `path`
matches the `null` field. The path uses aliases and collection indexes, as in
`["articleCollection", "items", 0, "author"]`, while `details.field` is always the
name in the schema. For a link in an array, the path ends with its index in the
returned page, as in `["article", "relatedCollection", "items", 1]`. Match on `code` and `details`, because the message can differ
from Contentful's. Foliolet does not send Contentful's `requestId`. Clients that
reject every response with `errors` need to accept partial data to read the rest.

Root fields such as `article(id: "missing")` are lookups, not links. They return
`null` without an error if the selected view has no entry of that type and ID.

### GraphQL previews

Start Foliolet with [`--preview-addr`](#preview-api) and send draft queries to
that address, on the same GraphQL paths. There, `preview: true` on a resource or
a collection selects the latest drafts, including those of unpublished
resources. Without the argument, a query reads the published data, as it does on
the Delivery address.

```sh
./foliolet serve --seed testdata/seeds/graphql --preview-addr 127.0.0.1:8081
```

A frontend can use one query for both cases. It only changes the address and a
variable.

```js
const document = `
  query ArticlePage($id: String!, $preview: Boolean!) {
    article(id: $id, preview: $preview) {
      title
      author { name }
      liveAuthor: author(preview: false) { name }
    }
    published: articleCollection(order: rank_DESC, limit: 3) { items { title } }
  }
`;

async function articlePage(id, preview) {
  const host = preview ? "127.0.0.1:8081" : "127.0.0.1:8080";
  const response = await fetch(`http://${host}/content/v1/spaces/fixtures`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query: document, variables: { id, preview } }),
  });
  const { data, errors } = await response.json();
  // Broken links have this extension. The rest of the data is still usable.
  const failure = errors?.find((error) => !error.extensions?.contentful);
  if (failure) throw new Error(failure.message);
  return data;
}

(await articlePage("draft", false)).article; // null
(await articlePage("draft", true)).article.title; // "Draft"
```

- Linked resources inherit `preview` from the closest field that sets it.
  `author` above follows `$preview`, `liveAuthor` is always the publication, and
  `published` does not use drafts. All selections of a request read the same state
  of the database.
- A link whose target is not in the selected view returns `null` with an
  [error](#partial-graphql-responses). `liveAuthor` therefore reports an author
  that was never published.
- Locale fallback, filters, ordering, `total`, links, and assets use the view that
  their field selects. The default order of drafts is that of their last change.
- The address authorizes drafts, not the token. On the Delivery address, which any
  site can read, a field with `preview: true` is `null` and returns a GraphQL
  error. The preview address accepts the same hosts and web pages as the REST
  Preview API and returns `403` to others.
- Queries do not publish anything, change versions, or send Webhooks.

### Rich Text

A Rich Text field returns the stored document as `json` and the entries and
assets that it refers to under `links`. Query either or both. This example
renders the `content` field of the seed's `intro` article with
`@contentful/rich-text-html-renderer`. Save it as `render.mjs`, install that
package, and run it with Node.js.

```js
import { documentToHtmlString } from "@contentful/rich-text-html-renderer";

const query = `{
  article(id: "intro") {
    content {
      json
      links {
        entries {
          inline { sys { id } ... on Author { name } }
          hyperlink { sys { id } }
          block { sys { id } ... on Author { name } ... on Article { title } }
        }
        assets {
          hyperlink { sys { id } url }
          block { sys { id } title url }
        }
      }
    }
  }
}`;
const response = await fetch("http://127.0.0.1:8080/content/v1/spaces/fixtures", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ query }),
});
const { data, errors = [] } = await response.json();
for (const { message } of errors) console.warn(message);

const { json, links: { entries, assets } } = data.article.content;
const escape = (text) => text.replace(/[&<>"]/g, (character) => `&#${character.charCodeAt()};`);

// Finds the linked resource of a node. Unavailable targets are null.
const render = (resources, html) => (node, next) => {
  const resource = resources.find((item) => item?.sys.id === node.data.target.sys.id);
  return resource ? html(resource, next(node.content)) : next(node.content);
};
console.log(documentToHtmlString(json, {
  renderNode: {
    "embedded-entry-inline": render(entries.inline, ({ name }) => escape(name)),
    "entry-hyperlink": render(entries.hyperlink, ({ sys }, text) => `<a href="/articles/${sys.id}">${text}</a>`),
    "embedded-entry-block": render(entries.block, ({ name, title }) => `<aside>${escape(name ?? title)}</aside>`),
    "asset-hyperlink": render(assets.hyperlink, ({ url }, text) => `<a href="${escape(url)}">${text}</a>`),
    "embedded-asset-block": render(assets.block, ({ title, url }) => `<img src="${escape(url)}" alt="${escape(title)}">`),
  },
}));
```

| Selection under `links` | Node type |
| --- | --- |
| `entries.inline` | `embedded-entry-inline` |
| `entries.hyperlink` | `entry-hyperlink` |
| `entries.block` | `embedded-entry-block` |
| `assets.hyperlink` | `asset-hyperlink` |
| `assets.block` | `embedded-asset-block` |

Each list follows document order and contains a target once, even if several
nodes of that type refer to it. A target that is not in the view selected by
[`preview`](#graphql-previews) is `null` in its position and adds an
`UNRESOLVABLE_LINK` [error](#partial-graphql-responses) whose `path` ends with
that position. The seed's `missing` author is such a target. Queries for `json`
alone do not resolve links and report no such errors.

The `locale` of the field selects the document and carries over to its targets,
as does the `preview` selection of the entry. Entries always use the `Entry`
interface, also if the field restricts the allowed content types. Each field
generates types such as `ArticleContent` and `ArticleContentLinks`, which count
as names of the schema for collisions.

The cross-space nodes `embedded-resource-block`, `embedded-resource-inline`, and
`resource-hyperlink` appear only in `json`. There is no `links.resources`. Rich
Text fields cannot be used in `where` or `order`.

### Supported GraphQL subset

- Each model ID gives an object type such as `Article` and root fields such
  as `article(id: String!)` and `articleCollection`. Field and root names use
  lower camel case, and type names use PascalCase. Dashes, underscores, and
  periods separate words. Invalid generated names and name collisions return a
  GraphQL schema error for the catalog. Introspection exposes the generated schema.
  It follows the activated [content types](#content-types) without a restart.
- Entries expose `sys.id`, Symbol and Text as `String`, Integer as 32-bit
  `Int`, Number as `Float`, Boolean, Date as `DateTime`, and single Entry and
  Asset links. Add `"validations": [{"linkContentType": ["author"]}]` to
  a Link field to expose one declared target type directly. Other Entry links
  use the `Entry` interface with `sys` and inline fragments for model fields.
  Missing and wrong-type targets, and unpublished ones without `preview`, return
  `null` with an [error](#partial-graphql-responses). Assets expose `sys.id`,
  `title`, `description`, and `url`, plus `asset` and `assetCollection` root
  fields. Asset URLs expand local paths and use HTTPS for protocol-relative URLs.
  Location, object, and cross-space references are omitted from the schema.
- Rich Text fields expose the document and its targets as described in
  [Rich Text](#rich-text).
- An array of symbols such as `tags` is a `[String]` that accepts `locale`. An
  array of links such as `related` becomes `relatedCollection`, which accepts
  `locale`, `preview`, `skip`, and `limit` with the same rules as the root
  collections. Its type follows `linkContentType` in the `validations` of the
  field's `items`. One type gives that type's collection, as in
  `ArticleCollection`. Several types give a union, as in `ArticleSourcesItem`.
  Without the validation, items use the `Entry` interface. Asset links use
  `AssetCollection`.
- Link collections keep the stored order and duplicate links. Each broken link is
  `null` in `items` with an [error](#partial-graphql-responses), and counts toward
  `total`. An unset or `null` array gives an empty collection for links and
  `null` for symbols. Link collections do not support `where` and `order`, and
  root collections cannot be filtered or ordered by array fields.
- One operation can resolve up to 100,000 fields, symbols, and links of
  collections and Rich Text in total. Beyond that it returns an error and no
  data. A `limit` on nested collections keeps queries below it.
- Collections accept equality filters for Symbol, Integer, Number, Boolean,
  Date, and `sys` as in `where: {sys: {id: "intro"}}`. Order by these same
  properties with enum values such as `title_ASC`, `rank_DESC`, and
  `sys_id_ASC`. The default follows Delivery's publication order. `skip`
  defaults to 0, `limit` defaults to 100 and caps at 1000, and `total` counts
  matches before pagination.
- `locale` cascades from the root through linked resources and can be set on
  individual fields. Delivery's default locale and fallback rules apply,
  including for filters and sort keys. Mutations and subscriptions return GraphQL
  errors.
- `preview` can be set on resources, collections, and links, but
  `preview: true` requires the [preview address](#graphql-previews). A `preview`
  URL parameter other than `false` returns `400`.

## Native seed format

A seed directory contains a required `seed.json` manifest. This example defines
an empty catalog. The `space` and `environment` identify the scope served by the
running instance.

```json
{
  "version": 1,
  "space": "fixtures",
  "environment": "main",
  "locales": [
    {"code": "en-US", "default": true},
    {"code": "en-GB", "fallback": "en-US"}
  ],
  "contentTypes": []
}
```

Provide exactly one default locale. Non-default locales can name a configured
fallback locale using its exact code. Locale codes must be unique regardless
of case, and fallback chains must end without a cycle. Entry and asset field
values are objects keyed by locale, such as `"title": {"en-US": "Example"}`.
Lists, asset file details, and ordinary Contentful Link objects can be used as
values. A link may refer to an absent or draft resource.

Define content types in `contentTypes` with an `id`, optional `name`,
`description` and `displayField`, and optional `fields`. Each field definition can
give its `id`, `name`, `type`, `required`, `localized`, `linkType`, and for
arrays, `items` with a `type` and optional `linkType`. Fields and `items` can
also have a list of `validations`, which [limit the values](#custom-validations)
that can be published. A field without `"localized": true` is not localized, and
Delivery reads it from the default locale. A field with `"omitted": true` is only
available through the Management API. `defaultValue` applies to
[entries that this API creates](#default-values), but not to those of the seed.
`disabled` and `allowedResources` are returned by the API and have no other
effect. Entries reference a declared content type with `contentType`. All content types of a seed
are activated.

Store resources inline in the manifest's `entries` and `assets` arrays or as
individual JSON objects in `entries/*.json` and `assets/*.json`. The `id` inside
each object identifies the resource. IDs must be unique within each kind
regardless of the filename or where the resource is declared. An entry and an
asset may share an ID. Files are read as a complete fixture before startup.

### Publication and metadata

| `status` | Current draft | Published snapshot | Default `sys.version` |
| --- | --- | --- | --- |
| Omitted or `draft` | `fields` | Absent | 1 |
| `published` | `fields` | Independent copy of `fields` | 2 |
| `changed` | `fields` | Required `publishedFields` | 3 |

Omitted `fields` gives an empty field map. Explicit `sys` metadata may override
defaults. `createdAt` defaults to `1970-01-01T00:00:00Z` and `updatedAt` to
`createdAt`. For a published snapshot, `publishedAt` defaults to `updatedAt`
and `firstPublishedAt` to `publishedAt`. Timestamp overrides use RFC 3339.
Snapshot `publishedVersion` and `revision` default to 1. The Management
`publishedCounter` defaults to the seeded revision. With an explicit
`publishedVersion`, the automatic draft version is one greater for `published`
and two greater for `changed`. Explicit version overrides must agree with the
chosen state. Omitted values are independent of the wall clock and file order.

See the [empty](testdata/seeds/empty/seed.json),
[populated](testdata/seeds/populated/seed.json), and
[unpublished edits](testdata/seeds/unpublished-edits/entries/intro.json)
fixtures.

### Local asset files

Foliolet can serve the files of assets from the local disk. In the `file` value of
a locale, replace `url` with `localFile`. `fileName` and `contentType` are
required.

```json
{
  "id": "card",
  "status": "published",
  "fields": {
    "title": {"en-US": "Card"},
    "file": {
      "en-US": {
        "localFile": "cards/card.png",
        "fileName": "card.png",
        "contentType": "image/png"
      }
    }
  }
}
```

`localFile` is a path with `/` separators inside the `files` directory of the
seed. Pass `--asset-files <directory>` to use another directory, such as the
public directory of an application. Startup fails if a file is missing or
outside the directory, including through a symbolic link.
[Without a seed](#start-without-the-seed), it only writes a warning. The
[local files](testdata/seeds/local-files/seed.json) fixture is a complete example.

Delivery and Management return a `url` below `/files/` in place of `localFile`.
It starts with `http://` and the `Host` of the API request, so it fits an
ephemeral port and a published container port. If other clients need a different
address, for example a browser that shows pages rendered in another container,
or if a proxy adds TLS, set it with `--public-url`.

```sh
./foliolet serve --seed testdata/seeds/local-files --public-url http://localhost:8080
```

`GET` and `HEAD` return the file with its seeded `contentType` and support range
requests. Pages of every origin can read the files, for example on a canvas.
Query parameters are ignored, including Images API transformations such as `w`
and `fm`, so the original file is returned. Only files that the seed refers to
are served, and the directory cannot be listed. This includes the files of
drafts and unpublished assets for clients that know the URL. Files are read from
the disk on every request.

Assets with a `url` keep it unchanged. Foliolet makes no requests to it.

## Import a Contentful export

Pass `--import <file>` instead of `--seed` to start from a JSON file written by
[contentful-export](https://github.com/contentful/contentful-export).

```sh
./foliolet serve --import testdata/exports/management.json
```

Foliolet reads the local file once, converts it in memory, and applies the
native seed validation. It does not contact Contentful or download assets, and
keeps exported asset URLs as metadata unless you pass the directory of the
[downloaded files](#downloaded-asset-files). Reset restores the imported state.
Remove personal data and secrets from an export before sharing it.

| Export section | Handling |
| --- | --- |
| `locales` | Code, default, fallback, and optional settings |
| `contentTypes` | ID, name, description, display field, and field definitions with their [validations](#custom-validations), including unpublished model changes, but without [default values](#default-values) |
| `entries`, `assets` | Localized fields, links, versions, timestamps, and publication counters |
| All others | Ignored, including `webhooks`, `roles`, `tags`, `editorInterfaces`, and `releases` |

Resource tags and users are also ignored. Exported webhooks and their
credentials stay inactive. Use `--webhooks` to configure local ones.

### Publication state

A default export holds the latest values from the Management API. It does not
hold the previously published values of a resource with newer changes.

| Exported resource | Imported as |
| --- | --- |
| `version` is one more than `publishedVersion` | Published |
| `version` is higher than that | Draft with a warning |
| `publishedVersion` without `version` or `revision` | Draft with a warning |
| Locale-based publishing with unpublished values in a locale | Draft with a warning |
| No `publishedVersion` or `revision` | Draft |
| `revision` without `version`, from an export with `deliveryToken` | Published |
| `archivedVersion` | Skipped with a warning |

Delivery does not serve a resource imported as a draft, but
[Preview](#preview-api) does. Warnings go to stderr
and name the resource. To serve the published values of resources with newer
changes, export with `deliveryToken` and without `includeDrafts`.

### Downloaded asset files

`contentful-export` with `downloadAssets` saves the files of assets below its
`exportDir`. Pass that directory as `--asset-files` to serve them.

```sh
./foliolet serve --import testdata/exports/management.json --asset-files testdata/exports
```

For each locale, Foliolet looks for `<host>/<decoded path>` of the exported `url`,
such as `images.ctfassets.net/<space>/<asset>/<token>/card.png`. Delivery and
Management then return a URL that Foliolet serves in the same way as other
[local asset files](#local-asset-files), including `--public-url`. URLs in entry
fields, for example in Markdown text, do not change.

The exporter does not record failed downloads and can leave an empty file for
them. If a file is missing, empty, unreadable, or outside the directory,
including through a symbolic link, the locale keeps its exported URL. The same
applies if its `contentType` is missing or invalid. A warning names the asset and
the locale. Startup fails if the directory itself cannot be opened.

### Export options

| Option | Support |
| --- | --- |
| `environmentId`, `queryEntries`, `queryAssets`, `skipAssets`, `skipContent` | Supported. Links to resources outside the export are unresolved |
| `includeDrafts`, `includeArchived`, `deliveryToken` | Supported as described above |
| `skipEditorInterfaces`, `skipRoles`, `skipTags`, `skipWebhooks`, `skipReleases`, `stripTags`, `includeExperienceOrchestration` | No effect on the import |
| `downloadAssets` | Files are served with `--asset-files`, as described in [Downloaded asset files](#downloaded-asset-files) |
| `skipContentModel`, `contentOnly` | Not supported because locales and content types are required |

### Omitted metadata

The space and environment come from the `sys` links of the exported resources
and must agree. At least one resource must name the space. The environment
defaults to `master`. Other omitted values use the defaults of the
[native format](#publication-and-metadata), except that a missing `revision`
uses `publishedCounter`. Unpublished resources do not keep their publication
history. Locales disabled for Delivery are served with a warning. Fields marked
`omitted` stay available through the Management API and are hidden from
Delivery, Preview, and GraphQL.

### Upgrade an imported database with omitted fields

If an earlier version created your database from an export with omitted fields,
stop Foliolet and [back up the file](#upgrade-with-a-database-file). Start it once
with the original export, the same asset file options, and `--upgrade-database`.

```sh
./foliolet serve --import export.json --database foliolet.db --upgrade-database
```

This applies the omission flags to content types that still have their
original imported definitions. It preserves entries, assets, sync tokens
(where supported by the original schema), and content types edited through the
Management API. For an edited content type, you can
[set and activate the flags through the Management API](#delete-a-field).
Later starts can use the original export without `--upgrade-database`.

## Management API

The Management API serves lookups of the seeded space and environment and allows
creation, reading, replacement, and deletion of [content types](#content-types)
and of entry and asset drafts. The official Management SDK selects this API
through its user-agent header.
Raw HTTP clients can select it by sending
`Accept: application/vnd.contentful.management.v1+json`.

The Management API returns `403 AccessDenied` for requests that a web page
could send without your consent. An `Origin` header must name a loopback host or
the same host and port as the request. The `Host` header must be an IP address,
`localhost` or a name below it, a name without a dot such as a Compose service,
or `host.docker.internal`. To use another host name, pass `--allow-host <name>`
without a port. Repeat the option to allow several names.

Supply `X-Contentful-Content-Type` with an activated content type to create an
entry. A collection POST
generates an ID, and a PUT to an unused entry ID uses that ID. Send the
current `X-Contentful-Version` to replace an existing draft. A stale version, or
a PUT without a version to an ID that is in use, returns `409 VersionMismatch`
and changes nothing. Updating a draft preserves the published
snapshot, and a published entry must be unpublished before deletion.

Publish with PUT to `/entries/<id>/published` and the current entry version.
Foliolet returns `400 BadRequest` if the version is missing. Contentful marks the
header as optional and does not document its response without it, so do not rely
on this response.
Required fields use the default locale, or every non-optional locale for
localized fields. Mark a non-default seed locale with `"optional": true` to
allow its required translations to be omitted. A validation failure returns
`422 ValidationFailed`. After a successful publish, Delivery reads the new
snapshot. DELETE on the same path removes the snapshot while keeping the
draft and publication history.

### Default values

A new entry gets the `defaultValue` of each field that the request leaves out.
It comes from the activated content type and maps locales to values.

```json
{
  "id": "title",
  "name": "Title",
  "type": "Symbol",
  "localized": true,
  "defaultValue": {"en-US": "Untitled", "en-GB": null}
}
```

- Fields of the type `Symbol`, `Text`, `Integer`, `Number`, `Date`, or `Boolean`,
  and arrays of `Symbol` can have default values. They are ignored for other types
  and for unknown locales.
- A field that is not localized only gets the value of the default locale.
- A `null` is stored as the value of its locale, so Delivery does not use the
  fallback locale.
- A field in the request gets no default values, even if it is null or empty or
  lacks some locales. This follows the
  [reference](https://www.contentful.com/developers/docs/references/content-management-api/content-types/),
  which applies them to fields that are not provided. It has not been compared with
  Contentful for a field with only some locales.
- Invalid default values do not prevent the creation of an entry, but its
  [publication](#field-validation).

Updates do not add default values, and a changed default does not affect existing
entries.

### Content types

Setup scripts can manage the content model with the official Management SDK under
`/spaces/<space>/environments/<environment>/content_types`.

```js
const draft = await client.contentType.createWithId({ contentTypeId: "article" }, {
  name: "Article",
  displayField: "title",
  fields: [{ id: "title", name: "Title", type: "Symbol", required: true, localized: false }],
});
await client.contentType.publish({ contentTypeId: "article" }, draft);
```

| Operation | Request |
| --- | --- |
| List with `skip` and `limit`, and read | `GET /content_types` and `GET /content_types/<id>` |
| List activated definitions with `skip` and `limit` | `GET /public/content_types` |
| Create with a generated ID | `POST /content_types` |
| Create with an ID, or update with `X-Contentful-Version` | `PUT /content_types/<id>` |
| Activate, which requires `X-Contentful-Version` | `PUT /content_types/<id>/published` |
| Deactivate | `DELETE /content_types/<id>/published` |
| Delete | `DELETE /content_types/<id>` |

A stale version returns `409 VersionMismatch`, as does a PUT without a version for
a used ID. Activating without a version returns `400 BadRequest`, as when
[publishing an entry](#management-api). Reads and lists return the latest draft. Delivery,
Preview, GraphQL, and the [validation of entries](#field-validation) only use the
definition that was activated last, from the next request on.

An invalid definition returns `422 ValidationFailed` and changes nothing.
`details.errors` lists every problem with a `path` such as `["fields", 0, "type"]`.

- The content type and its fields need a `name`, and field IDs must be unique.
  `displayField` must name one of the fields.
- A draft can have up to 50 fields. Fields with `"omitted": true` count toward
  the limit. Fields removed from the draft, including those marked
  `"deleted": true`, do not count.
- Fields need one of the [listed types](#field-validation). A `Link` needs the
  `linkType` `Asset` or `Entry`, and an `Array` needs `items` of the type `Symbol`,
  `Link`, or `ResourceLink`.
- The type of an activated field cannot change, including its `linkType` and
  `items`. Delete the field first, or use another ID.
- Malformed [validations](#custom-validations) are rejected as at startup. Rules
  that are not enforced are accepted without a warning.

A seed can leave out names and types. An update accepts these gaps as long as it
does not change the affected property. Seeds and imported exports can start with
more than 50 fields in a content type. While a draft is over the limit, it can be
updated as long as its field count stays the same or decreases. Other properties,
such as `metadata`, return `400 BadRequest`.

#### Hide a field from editors

`"disabled": true` corresponds to
[*Hide field when editing*](https://www.contentful.com/help/fields/hide-field-when-editing/)
in the Contentful web app. Foliolet has no editor, so it only stores the setting.
Unlike with `omitted`, Delivery, Preview, and GraphQL still return the field.

A content type with a field that is both `disabled` and `required` can be activated,
but an entry without a value for the field cannot be published.

The [reference of Contentful's Management API](https://www.contentful.com/developers/docs/references/content-management-api/content-types/)
says that Delivery and Preview skip disabled fields. Foliolet does not follow it here,
because recorded responses of both APIs contain them.

#### Delete a field

[As in Contentful](https://www.contentful.com/developers/changelog/field-deletion/),
an activated field must be omitted before it can be deleted.

1. Set `"omitted": true` on the field and activate the content type. Delivery,
   Preview, and GraphQL no longer return the field, and queries that use it fail.
   The Management API still returns its values, and entries can still be edited.
   Remove the property and activate again to undo this step.
2. Update the content type without the field, or with `"deleted": true` on it. The
   response no longer contains the field.
3. Activate the content type again. This deletes the values of the field from the
   drafts and published versions of all its entries and cannot be undone.

Entries keep their versions, timestamps, and publication status in all steps.
[Synchronization](#synchronization) therefore does not report them, and a client
keeps the old values until an entry is published again or it starts over with
`initial=true`. `omitAndDeleteField` of the SDK covers steps 1 and 2.

#### Change a field ID

[As in Contentful](https://www.contentful.com/developers/docs/references/content-management-api/content-types/),
the `newId` property of a field in an update replaces its ID.

```js
const current = await client.contentType.get({ contentTypeId: "article" });
const renamed = await client.contentType.update({ contentTypeId: "article" }, {
  ...current,
  fields: current.fields.map((field) => (field.id === "title" ? { ...field, newId: "headline" } : field)),
});
await client.contentType.publish({ contentTypeId: "article" }, renamed);
```

1. The update renames the field in the draft, and the response already has the new
   ID. Later updates must use it too. A `displayField` with the previous ID changes
   to the new one. Entries, Delivery, Preview, and GraphQL keep the previous ID.
2. The activation moves the values in the drafts and published versions of all
   entries to the new ID. From then on, every API only knows the new ID, and writes
   and queries with the previous one fail.

As with a deleted field, entries keep their versions, timestamps, and publication
status, and synchronization does not report them.

A new ID must start with a letter and have at most 64 letters, digits, or
underscores. It must not be the ID of a field in the same update or of another
activated field. Otherwise the update returns `422 ValidationFailed`. The previous
ID can be used for another field after the activation.

Contentful's reference only describes the property. When values move and that
entries keep their versions follows the behavior that the `contentful-migration`
package relies on.

#### Delete a content type

A content type must be deactivated before it can be deleted, and it can only be
deactivated without entries. Unpublish and delete all entries of the type first,
including drafts. Otherwise the request returns `400 BadRequest` and changes
nothing, so no entry is ever left without its content type.

Changes last as long as those to entries. A [database file](#keep-state-across-restarts)
keeps them, whether or not a later start has the original seed. A
[reset](#local-test-controls) restores the content types of the seed. Content types
do not send Webhooks. Editor interfaces, snapshots, and the `contentful-migration`
tool are not supported.

### Field validation

Entry fields are checked against the activated content type. A rejected
request changes nothing and sends no Webhook. `details.errors` lists every
problem with a `path` such as `["fields", "title", "en-US"]`. Array elements add
their index to the path.

| Request | Checks | Error |
| --- | --- | --- |
| Create or update | Undeclared field IDs | `422 UnknownField` |
| Create or update | Type and limits of every supplied value | `422 InvalidEntry` |
| Publish | Both of the above, required fields, and [custom validations](#custom-validations) | `422 ValidationFailed` |

Drafts can leave out required fields. A null translation counts as missing.

| Field type | Accepted value |
| --- | --- |
| `Symbol`, `Text` | String of up to 256 or 50,000 characters |
| `Integer`, `Number` | Number from -2^53 to 2^53, without a fraction for `Integer` |
| `Boolean` | `true` or `false` |
| `Date` | ISO 8601 string in one of the [forms that Delivery reads](#delivery-api) |
| `Location` | Object with `lat` from -90 to 90 and `lon` from -180 to 180 |
| `Object` | JSON object or array |
| `RichText` | Object with the `nodeType` `document`, a `data` object, and a `content` array. The nodes inside it are not checked |
| `Link` | Link object with a valid `id` and the declared `linkType` |
| `ResourceLink` | ResourceLink object with a `urn` and the declared `linkType` |
| `Array` | List of values that match `items` |

A well-formed link can refer to a missing or draft resource, also when
publishing. Delivery reports such a link as `notResolvable`. Only a
[`linkContentType` rule](#linked-content-types) restricts the entries that a link
can refer to.

Undeclared parts of a minimal seed are not checked. A content type without
`fields` accepts every field, and a field without a `type` or with a type that is
not in the table accepts every value. An `Array` without `items` accepts every
list, and a `Link` without a `linkType` accepts entries and assets.
Startup does not apply these checks to seeds and imported exports, so an entry
that does not match its content type can be read but not published again. The same
applies to entries that do not match a newly activated definition.

### Custom validations

A content type can restrict its fields further with `validations`, in the
[format of Contentful](https://www.contentful.com/developers/docs/references/content-management-api/content-types/).
The rules are the same for native seeds and imported exports.

```json
{
  "id": "tags",
  "type": "Array",
  "validations": [{"size": {"max": 3}}],
  "items": {"type": "Symbol", "validations": [{"in": ["go", "web"]}]}
}
```

| Rule | Types | Accepted value |
| --- | --- | --- |
| `size` | `Symbol`, `Text`, `Array` | From `min` to `max` characters or array elements |
| `range` | `Integer`, `Number` | From `min` to `max` |
| `in` | `Symbol`, `Text`, `Integer`, `Number` | One of the listed values |
| `regexp` | `Symbol`, `Text` | String with a match for the [`pattern`](#regular-expressions) and `flags` |
| `unique` | `Symbol`, `Integer`, `Number`, but not in `items` | Value that [no other published entry has](#unique-values) |
| `linkContentType` | `Link` to an entry | Link to an entry of one of the [listed content types](#linked-content-types) |

Both limits are inclusive, and either can be omitted or null. The types apply to
the field or, for rules in `items`, to each array element.

Publishing checks every supplied value in every locale. Drafts can be saved with
values that break a rule. Missing and null values pass, so add
`"required": true` if a field needs a value. An empty string is a value of size 0.
A rejected publication keeps the version and the published snapshot. The items of
`details.errors` have the rule as their `name` and contain the `min` and `max`,
the `expected` values, or the `conflicting` entries.

Foliolet does not enforce other rules, such as `prohibitRegexp`, `dateRange`, and
`nodes`, or a supported rule on another type. For each of them, a warning at
startup names the content type and the field. The same applies to a regular
expression that is not supported. Any other malformed rule from the table stops
the startup if it is on a supported type.

Management reads of a content type return all rules as supplied, including those
that are not enforced and the optional `message`. Error details do not contain the
`message`.

#### Unique values

`{"unique": true}` compares a value with the published snapshots of all other
entries of the same content type, in the same field and locale. Strings must be
equal including case, and numbers by value. The same value can appear in another
content type, field, or locale.

A draft does not reserve its value. The published value of an entry stays in use
until the entry is published with another value or unpublished. An entry can
always be published again with its own value. If several entries compete for a
value, the first publication succeeds. Entries that already share a value in a
seed or an export stay published, but publishing one of them again fails.
Contentful documents the check on publication within a content type. The
separate check of each locale follows the
[slug editor](https://github.com/contentful/field-editors) of its web app.

#### Regular expressions

The `pattern` uses JavaScript syntax and can match any part of the value. Add `^`
and `$` to check the whole value. `flags` can be omitted or null.

| Flags | Effect |
| --- | --- |
| `i`, `m`, `s` | As in JavaScript, except for the line ends below |
| `u` | Allows `\u{…}` and `\p{…}` |
| `g` | None |
| Others | Not supported |

Like [Contentful](https://www.contentful.com/help/fields/available-validations/regular-expression/),
Foliolet matches with an RE2 engine. The differences to JavaScript are:

- Matching always uses code points and Unicode case folding, as with the flag `u`.
  `\b` and `\w` only recognize ASCII letters, digits, and `_`.
- With the flag `m`, only a line feed ends a line for `^` and `$`.
- Lookaheads, lookbehinds, backreferences, inline flags, and repeat counts above
  1000 are not supported.
- Escaped letters without a special meaning in JavaScript, such as `\A` or `\z`,
  and class names such as `[[:alpha:]]` are not supported, because RE2 gives them
  another meaning. The same applies to `\p{…}` without the flag `u` and to
  `\P{…}` with the flag `i`.

An unsupported or invalid expression is not enforced. The warning at startup
contains the expression and the reason.

#### Linked content types

`linkContentType` lists the IDs of the accepted content types. Use it in `items`
to check each link of an array. An empty list accepts every entry. The check
applies to every existing target, including a draft, because its content type is
already known. A link to a missing entry passes.
[GraphQL](#partial-graphql-responses) also checks the rule when it reads a link,
which covers seeded entries and targets that were created after the publication.

### Lists

Content type, entry, asset, and webhook definition lists accept these query
options.

| Option | Lists | Value |
| --- | --- | --- |
| `skip` | All | Number of items to pass over. Defaults to 0 |
| `limit` | All | Maximum number of items to return, from 0 to 1000. Defaults to 100 |
| `content_type` | Entries | ID of an activated content type |

The response repeats the applied `skip` and `limit`, and `total` counts the
matches before paging. Entries and assets are ordered by ID and content types and
webhook definitions by creation, so increasing `skip` by the page size reads every item
once while the list does not change. Other options, repeated options, and
invalid values return `400 BadRequest`.

```js
const page = await client.entry.getMany({
  query: { content_type: "article", skip: 100, limit: 100 },
});
```

### Assets

The same operations are available under `/assets` for the metadata of files
that are already available. Version checks, publication, and deletion follow
the entry rules. Assets have no content type, and a PUT without
`X-Contentful-Version` creates an asset or returns `409 VersionMismatch` for a
used ID. An asset and an entry with the same ID have separate versions and revisions.

| Localized field | Value |
| --- | --- |
| `title`, `description` | String |
| `file` | Object with nonempty `url`, `fileName`, and `contentType` strings, and optional `details` |

`details` can contain an integer `size` and an `image` object with integer
`width` and `height`. A null translation is stored as supplied. Other fields
and file properties return `400 BadRequest`. Publishing requires a file in the
default locale and a `url` in every supplied file.

Foliolet stores the `url` without requesting it. For a
[local asset file](#local-asset-files), reads, write responses, and Webhook
payloads contain the served URL with the address of the Management request or
`--public-url`. Sending this URL back keeps the reference to the local file, also
when its scheme, host, or port differ. Any other `url` replaces the reference.
Edits to `fileName` and `contentType` change the metadata but not the served
file. Updating, unpublishing, or deleting the asset does not remove the file.
Reset restores the seeded reference.

Binary uploads, the `upload`
and `uploadFrom` file properties, and asset processing return
`400 BadRequest`. An Images API is not available. Writes also reject `localFile`.

## Webhooks

Pass `--webhooks <file>` to subscribe to committed entry and asset changes.
The file is a JSON array of named subscriptions.

```json
[
  {
    "name": "rebuild",
    "url": "http://127.0.0.1:9000/rebuild",
    "topics": ["ContentManagement.Entry.publish", "ContentManagement.Entry.unpublish"]
  }
]
```

Topics use the `ContentManagement.Entry.` or `ContentManagement.Asset.` prefix
with `create`, `save`, `publish`, `unpublish`, or `delete`. The payload of an
unpublish or delete event is a `DeletedEntry` or `DeletedAsset` tombstone.
Foliolet sends each matching event by HTTP POST after committing the update.
Seed imports emit no events.
By default, receivers must use loopback addresses. Pass
`--allow-external-webhooks` to allow other configured destinations. Redirects
must preserve the origin and POST method. Failed attempts are reported on
stderr.

### Retries and duplicates

By default, Foliolet sends each event once per subscription. Add these optional
settings to a subscription to test how a receiver handles failures and repeated
events.

| Setting | Value |
| --- | --- |
| `retryPolicy` | `none` (default) or `contentful` |
| `retryDelayMs` | Delay before each retry from 0 to 30000. Requires `contentful`, which defaults to 30000 |
| `timeoutMs` | Request timeout from 1 to 30000. Defaults to 2000 |
| `duplicates` | Extra deliveries of the same event after a success, from 0 (default) to 10 |

The `contentful` policy follows the
[documented default](https://www.contentful.com/developers/docs/extensibility/webhooks/overview/).
It retries HTTP 429 and 5xx responses up to two more times, about 30 seconds
apart. Other responses, timeouts, and connection errors are final. Contentful
allows a receiver 30 seconds to respond, which `"timeoutMs": 30000` reproduces.
Use a short `retryDelayMs` to keep tests fast.

```json
[
  {
    "name": "rebuild",
    "url": "http://127.0.0.1:9000/rebuild",
    "topics": ["ContentManagement.Entry.publish"],
    "retryPolicy": "contentful",
    "retryDelayMs": 20,
    "duplicates": 1
  }
]
```

Every attempt for an event sends the same payload and
`X-Contentful-Idempotency-Key`. Duplicates follow a successful delivery
immediately, and each has its own retries. No more duplicates follow one that
fails. Later events do not wait for a scheduled retry, so a retry can arrive
after a newer event.

### Request signatures

Set `FOLIOLET_WEBHOOK_SIGNING_SECRET` to sign every Webhook request of the
space, so that a receiver can
[verify it](https://www.contentful.com/developers/docs/webhooks/request-verification/)
with `verifyRequest` from `@contentful/node-apps-toolkit`. The secret must have
exactly 64 characters from `A-Z`, `a-z`, `0-9`, and `+/=_-`. Startup fails if the
variable is empty or malformed, and the error does not contain the value. Use a
secret that is only for local tests.

```sh
export FOLIOLET_WEBHOOK_SIGNING_SECRET="$(openssl rand -hex 32)"
./foliolet serve --seed testdata/seeds/populated --webhooks webhooks.json
```

For the container image, add `--env FOLIOLET_WEBHOOK_SIGNING_SECRET` to
`docker run`, which passes the exported value without repeating it.

| Header | Value |
| --- | --- |
| `X-Contentful-Signature` | HMAC-SHA256 of the method, the path with its query string, the signed headers, and the body |
| `X-Contentful-Signed-Headers` | Names of the signed headers: `Content-Type` and all `X-Contentful-*` headers except the signature |
| `X-Contentful-Timestamp` | Time of this request in milliseconds |

Every attempt has its own timestamp and signature, including retries,
duplicates, and followed redirects. The toolkit therefore accepts a retry after
30 seconds, although it rejects older signatures by default. Pass the path to
the receiver's check as it was sent, without decoding it. Like the toolkit,
the signature ignores everything after a second `?` in the URL. Without a
secret, requests have none of these headers.

Setup scripts can read, set, and delete the secret with the Management SDK under
`/spaces/<space>/webhook_settings/signing_secret`. Responses contain only the last
four characters as `redactedValue`. Without a secret, reading and deleting return
HTTP 404.

```js
await client.webhook.upsertSigningSecret({ spaceId: "fixtures" }, {
  value: process.env.WEBHOOK_SIGNING_SECRET,
});
```

A change applies to every later request, including retries and duplicates of
events that are already queued. Reset restores the secret from the startup
environment, or removes the secret if there was none. A restart uses only
the environment of the new process, also with `--database`. The secret does not
appear in logs, errors, or the [delivery controls](#local-test-controls).

### Management API definitions

Setup scripts can manage subscriptions with the official Management SDK under
`/spaces/<space>/webhook_definitions`. Listing, reading, creating, updating,
and deleting are supported. An update needs the current `X-Contentful-Version`,
which the SDK sends, and a stale version returns `409 VersionMismatch`.

| Property | Support |
| --- | --- |
| `name` | Nonempty string |
| `url` | The same destinations as the file, including `--allow-external-webhooks` |
| `topics` | `Entry` or `Asset` with `create`, `save`, `publish`, `unpublish`, or `delete`, such as `Entry.publish`. `*` can replace either part |
| `active` | Defaults to `true`. An update that omits it keeps the current state |
| `filters` | `equals`, `in`, and `not` constraints on `sys.environment.sys.id`. All must match |

As in [Contentful](https://www.contentful.com/developers/docs/extensibility/webhooks/filters/),
a webhook with missing or null `filters` applies only to the `master`
environment. If the seed uses another environment, filter for it or pass an
empty array to match every environment.

```js
await client.webhook.create({ spaceId: "fixtures" }, {
  name: "rebuild",
  url: "http://127.0.0.1:9000/rebuild",
  topics: ["Entry.publish"],
  filters: [{ equals: [{ doc: "sys.environment.sys.id" }, "main"] }],
});
```

Wildcards match only the events that Foliolet emits. Other topics, `regexp`
constraints, and filters on other properties return `400 BadRequest`. So do
custom headers, basic authentication, transformations, URL templates, retry
policies, and call logs.

Subscriptions from the file appear in the same list as `static-1`, `static-2`,
and so on in file order, with their URLs. They can be updated and deleted like
any other. An update keeps their retry, timeout, and duplicate settings. The
file itself does not change. Definitions created through the API send each
event once with the default timeout.

Foliolet selects the subscriptions for an event when it commits the event.
Later updates, deactivations, and deletions do not affect events that are
already queued, including their retries and duplicates. Reset discards those
events, removes the definitions created through the API, and restores the ones
from the file.

## Local test controls

The Foliolet-only controls accept only loopback clients by default and return
HTTP 404 to others. Pass `--allow-external-controls` to accept every client
that can connect, for example through a published container port. Anyone who
can reach the port can then reset the instance, so keep the port on a trusted
network. The `Host` header must still be one that the
[Management API](#management-api) accepts, including names from `--allow-host`.

A successful Management write to an entry or asset returns an `X-Foliolet-Event`
header containing the committed event ID.
Use `GET /__foliolet/deliveries/<event-id>` to inspect its matching subscriptions
and their outcomes. The response includes the topic, subscription names, and
available HTTP status codes. Each subscription lists its `attempts` in order
with an outcome of `success`, `failed`, or `timeout`, and marks deliberate
duplicates. Receiver URLs, headers, and payloads stay private.

Add `?wait_ms=1000` to wait up to one second for every matching subscription to
finish, including scheduled retries and duplicates. The upper bound is 5000
milliseconds. An inspection returns `pending`, `success`, or `failed`. A
subscription succeeds if its last attempt does. A wait that expires returns
HTTP 408 with `timeout` and the latest known outcomes. Events with no
subscribers complete immediately.

```sh
curl -X POST -H 'X-Foliolet-Control: reset' http://127.0.0.1:8080/__foliolet/reset
```

Reset waits for the current HTTP attempt, discards queued work and scheduled
retries, restores the startup seed with its content types, Webhook definitions, and
[signing secret](#request-signatures), clears event and delivery history, and
invalidates [sync tokens](#synchronization) in a single transaction. It returns
HTTP 204 on success. Previous event IDs then return HTTP 404. A concurrent mutation or reset can
return HTTP 409. New mutations during a reset receive HTTP 503. Start a separate
Foliolet process per parallel test worker.

A process that was started [without a seed](#start-without-the-seed) has no
state to restore. Its reset returns HTTP 501 and changes nothing. Queued Webhook
jobs also continue.

## Health checks

| Endpoint | HTTP 204 | HTTP 503 |
| --- | --- | --- |
| `GET /__foliolet/livez` | The process answers requests. It does not check the database | Never |
| `GET /__foliolet/readyz` | The instance can serve API requests, and a read from its database succeeded | During a reset, or if the database fails or stays busy for one second |
| `GET /healthz` | Same as `livez`. It stays available for existing setups | Never |

The endpoints also support `HEAD`. Unlike the [test controls](#local-test-controls),
they accept every client and any `Host` without `--allow-external-controls`, so
a Kubernetes `httpGet` probe can use them. They reveal no content or
configuration.

`readyz` fails during a [reset](#local-test-controls) because new mutations are
rejected until it ends. It succeeds again when the reset has returned, also if
the reset failed and kept the previous state.

`foliolet healthcheck` requests `readyz` and exits with status 0 if the instance
is ready and 1 otherwise. It checks `127.0.0.1:8080` by default. Pass `--addr` or
set `FOLIOLET_HEALTHCHECK_ADDR` to check another address, and `--timeout` to
change the limit of three seconds.

```sh
foliolet healthcheck --addr 127.0.0.1:9090 --timeout 1s
```

### Container health check

The image runs `foliolet healthcheck` as its `HEALTHCHECK`, so `docker ps` shows
whether the instance is ready. In Compose, other services can wait for it with
`service_healthy`. Set `FOLIOLET_VERSION` to the
[image tag](#install-a-release).

```yaml
services:
  foliolet:
    image: ghcr.io/ykzts/foliolet:${FOLIOLET_VERSION}
    read_only: true
    volumes:
      - ./testdata/seeds/populated:/seed:ro

  app:
    image: curlimages/curl
    command: --fail http://foliolet:8080/spaces/fixtures/environments/main/entries/intro
    depends_on:
      foliolet:
        condition: service_healthy
```

If `--addr` changes the port, set `FOLIOLET_HEALTHCHECK_ADDR` in the container
to match. Otherwise the container becomes unhealthy. `docker run --health-cmd`
does not work because it needs a shell, which the image does not contain.

```sh
docker run --rm --read-only -p 127.0.0.1:9090:9090 \
  --mount "type=bind,source=$PWD/testdata/seeds/populated,target=/seed,readonly" \
  --env FOLIOLET_HEALTHCHECK_ADDR=127.0.0.1:9090 \
  "ghcr.io/ykzts/foliolet:$FOLIOLET_VERSION" \
  serve --seed /seed --addr 0.0.0.0:9090
```

## Release a new version

[Release Please](https://github.com/googleapis/release-please) keeps a release
pull request open for unreleased `feat`, `fix`, `perf`, `deps`, `revert`, and
breaking changes on `main`. It updates `CHANGELOG.md` and
`.release-please-manifest.json`. Complete the
[release checklist](#release-checklist), then merge it to publish the release.
Do not create tags or releases by hand.

The first version is `v0.1.0`. Before `v1.0.0`, breaking changes increase the
minor version, and all other changes, including features, increase the patch
version. To choose the next version, include a `Release-As: 1.0.0` footer in the
body of a pull request before merging it.

Merging the release pull request creates the tag and a draft release. The
workflow then builds that tag, pushes the image to GHCR, uploads the archives
and `SHA256SUMS`, moves the `latest` and minor version
[image tags](#install-a-release), and publishes the draft. It does not move an
image tag that already points to a newer version.

If publication fails, the release stays a draft. Rerun the failed jobs, or start
the workflow again with the tag. It refuses a release that is already published.

```sh
gh workflow run release.yml --ref main -f tag=v0.1.0
```

If the tagged source cannot be built, merge a fix and release the next version.
Then delete the abandoned draft.

Release Please uses `GITHUB_TOKEN`, so no secret is needed. In the repository
settings, under Actions > General, a maintainer must enable "Allow GitHub Actions
to create and approve pull requests". GitHub does not start checks for changes
made with that token, so the workflow starts CI and packaging on the release
branch itself.

### Release checklist

Check these points before merging the release pull request.

- [ ] CI and packaging pass on the release branch.
- [ ] The schema versions of the previous release and `main` are compared.

  ```sh
  git fetch --tags origin main
  git grep 'schemaVersion =' v0.1.3 origin/main -- internal/store/file.go
  ```

- [ ] A disposable database file that the previous release created and that
  contains a local edit is opened with the new build and the same seed. The edit
  is still there, or startup fails and leaves the file unchanged.
- [ ] If the new build rejects the file, the release notes in the pull request
  have a breaking change that links to the
  [upgrade options](#upgrade-with-a-database-file), and the table there lists the
  new schema version.

The pull request that changed the format needs `!` after the type in its title,
such as `feat!:`, and a `BREAKING CHANGE:` footer in its body. Release Please
creates this note from the footer. With only the `!`, the note repeats the title
and does not explain the upgrade. If the footer is missing, add a
[commit override](https://github.com/googleapis/release-please#how-can-i-fix-release-notes)
to that merged pull request and run Release Please again.
