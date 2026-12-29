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

See the [Next.js example](examples/nextjs) for Docker Compose, Preview, and
local images.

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

### Tags

In [a native seed](testdata/seeds/metadata-tags/seed.json), declare tags in
`seed.json` with `id` and `visibility`. Assign public IDs with `tags` on an
entry or asset. For `changed` resources, use `publishedTags` for the published
snapshot. Foliolet skips private tags.

REST collections support `metadata.tags.sys.id[in]`. Tag administration,
other metadata filters, GraphQL tag queries, and concept assignments are
unsupported. Management and Webhook metadata arrays are empty.

## Validate published seed entries

Run this check in CI before serving a native seed directory.

```sh
./foliolet validate-seed --seed testdata/seeds/editorial
```

The command applies Management publication rules to published entry snapshots.
Failures exit with a nonzero status and report the entry ID, field path
(including the locale when applicable), and failed rule on standard error.
Delivery locale fallback does not satisfy a required translation. Entries with
unpublished edits are checked using `publishedFields`, and draft-only entries
are skipped. The command uses temporary in-memory state and needs no HTTP
listener. `serve` still loads seeds as before.

## Import a Contentful export

Start Foliolet with `--import export.json` to load a Contentful export that
includes the content model. New entries created through the Management API
receive the exported default values for fields they leave out. Imported
entries keep their original field values.

Only tag links with a matching top-level definition marked
`sys.visibility: "public"` are imported. Foliolet warns about dropped tag
and concept assignments. Use a new database to import tags that an earlier
release discarded.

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
