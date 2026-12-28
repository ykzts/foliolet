# Foliolet

Foliolet is an independent local emulator for Contentful workflows.

## Quick start

From the repository root, use a POSIX shell, `curl`, and the Go version in
[go.mod](go.mod) or newer. Make sure port 8080 is free. Build Foliolet and start
it with the included sample data.

```sh
CGO_ENABLED=0 go build -o foliolet ./cmd/foliolet
./foliolet serve --seed testdata/seeds/populated
```

When the server prints `FOLIOLET_ADDR=127.0.0.1:8080`, leave it running and
fetch the published `intro` entry from another terminal.

```sh
curl --fail --silent --show-error \
  http://127.0.0.1:8080/spaces/fixtures/environments/main/entries/intro
```

The JSON response includes `"title":"A tiny catalog"` in `fields`. Press
Ctrl+C in the server terminal to stop Foliolet.

## API support

- **Delivery and Preview.** Read published entries and assets with locale
  fallback, filters, linked resources, and synchronization through Delivery.
  Enable a separate Preview listener with `--preview-addr` to read drafts.
- **Management.** Edit content types, entries, and asset fields. Entry and
  asset writes support version checks, publishing, and unpublishing.
- **GraphQL Content API.** Query single entries, assets, and collections from
  the generated schema, including localized fields, links, and Rich Text.
  Root collections support equality filters, ordering, and pagination.
  Draft queries require the Preview listener and `preview: true`. The subset
  excludes mutations, subscriptions, location and object fields, and cross-space
  references.
- **Webhooks and test controls.** Subscribe to entry and asset changes, inspect
  delivery outcomes, and reset to the startup seed.

REST entry collections follow entry links up to `include` levels (one by
default) and return assets linked from those entries, including at the last
level. Use `include=0` to omit linked resources.

Foliolet serves one seeded space and environment per process. It accepts dummy
tokens for local SDK requests. State is in memory by default. Pass
`--database <path>` to persist content changes. Assets support
serving local files. Binary uploads, asset processing, and the Images API are
unsupported.

Delivery and Preview return public tag links in `metadata.tags` for entries,
assets, and included resources. Delivery Sync uses the same published metadata.
Untagged resources return empty arrays, and Sync and Webhook tombstones contain
only `sys`. Management responses and save and publish Webhook payloads return
empty metadata arrays.

Use `metadata.tags.sys.id[in]=nature,water` on a REST entry or asset collection
to match any of the listed public tag IDs. Delivery tests the published snapshot
and Preview tests the draft. The filter runs before pagination and selection.
`select` supports `metadata`, `metadata.tags`, and `metadata.concepts`.
These options work without a `content_type` parameter. Other metadata
operators, tag administration, GraphQL tag queries, and taxonomy concept
assignments and filters are unsupported.

### Assign tags in a native seed

In `seed.json`, declare tags at the top level with an explicit visibility, for
example `"tags": [{ "id": "nature", "visibility": "public" }]`. Add
`"tags": ["nature"]` alongside `fields` on any entry or asset, including resources
in separate files. A `published` resource uses those IDs in both snapshots.
A `changed` resource reads `tags` for its draft and `publishedTags` for its
published snapshot. An omitted list is empty.

Tag assignments must use declared IDs. Assignments to `private` tags are ignored
for both APIs. Management writes can publish the draft tags along with its
fields but cannot change the assignments.

## Import a Contentful export

Start Foliolet with `--import export.json` to load a Contentful export that
includes the content model. New entries created through the Management API
receive the exported default values for fields they leave out. Imported
entries keep their original field values.

Foliolet imports tag links whose definitions in the export's top-level `tags`
list have `sys.visibility: "public"`. Private tags and tags with missing or
unknown visibility are dropped with a warning, as are malformed links and
taxonomy concept assignments. An export with unpublished edits can only
supply the draft assignments when its published snapshot is unavailable.
Databases created by earlier releases keep their stored snapshots. Use a new
database to import tags that an earlier release discarded.

To apply omissions or default values to a locally edited type, update and
activate it through the Management API.

## Persistent databases

Use the original seed directory or Contentful export when starting a new
release with an existing database.

```sh
./foliolet serve --database ./state.db --seed testdata/seeds/populated
# If the database was created with a Contentful export:
./foliolet serve --database ./state.db --import ./export.json
```

Before reporting readiness, Foliolet applies supported schema migrations and
updates unchanged content types with exported field omissions and defaults
while keeping stored edits.
When a migration is needed, it first writes a SQLite backup beside the database
and prints its path to standard error. A missing or mismatched input or an
unsupported schema prevents the migration. After migration, you can reopen the
database with just `--database ./state.db` if you do not need seed-based resets.

To return to the earlier release, stop Foliolet and start that release with
the logged backup as its `--database` and the original seed or export options.
The backup contains the state from before migration. Pass `--reset-database`
with the seed or export only when you intend to replace stored contents.

## Releases

Prebuilt binaries are available from
[GitHub Releases](https://github.com/ykzts/foliolet/releases). Container images
are available from the [GitHub Container Registry](https://github.com/ykzts/foliolet/pkgs/container/foliolet).
Run `foliolet serve --help` for configuration options.

## License

Foliolet is licensed under the [Apache License 2.0](LICENSE). Release
archives include third-party notices. Run `foliolet licenses` to print the
notices embedded in a release binary.
