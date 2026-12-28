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

Entry and asset responses include `metadata: { "tags": [], "concepts": [] }`
alongside `sys` and `fields`. This also applies to included resources, published
resources in Sync, and save and publish Webhook payloads. Sync and Webhook
tombstones contain only `sys`. In Delivery and Preview collections, `select`
supports `metadata`, `metadata.tags`, and `metadata.concepts` without a
`content_type` parameter. Tag and concept assignments and metadata filters are
unsupported.

## Check local image responses

Foliolet serves the original file when a local asset URL has Images API
parameters. Start `foliolet serve` with `--warn-ignored-image-params` to report
ignored parameters on standard error. The warning lists parameter names only.
For example, start Foliolet with the local files fixture.

```sh
./foliolet serve --seed testdata/seeds/local-files --warn-ignored-image-params
```

In a second terminal, fetch the asset URL with `curl` and `jq`, then check the
response MIME type and the downloaded image's dimensions with ImageMagick.

```sh
asset_url=$(curl --fail --silent --show-error \
  http://127.0.0.1:8080/spaces/fixtures/environments/main/assets/card |
  jq -er '.fields.file.url')
curl --fail --silent --show-error --output card.png \
  --write-out '%{content_type}\n' "${asset_url}?w=10&fm=webp"
identify -format '%wx%h\n' card.png
```

The example prints `image/png` and `1x1`, the MIME type and dimensions of the
original. Use your frontend's image optimizer with the original asset URL if
you need resizing or format conversion in local tests.

## Import a Contentful export

Start Foliolet with `--import export.json` to load a Contentful export that
includes the content model. New entries created through the Management API
receive the exported default values for fields they leave out. Imported
entries keep their original field values.

If an imported entry or asset has tag or concept assignments, Foliolet drops
those assignments and prints a warning with the resource ID. Native seeds
cannot assign tags or concepts.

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
