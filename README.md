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
  Root entry collections also support `<field>_contains` on `Symbol` and `Text`
  fields. It matches a case-insensitive substring of at least two characters in
  the selected locale or its fallback, using the requested published or preview
  view. It can be combined with equality filters. The collection total counts
  all matches before `skip` and `limit` are applied.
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
`--database <path>` to persist content changes. Assets can serve local files.
Binary uploads and asset processing are unsupported.

### Local image transformations

Append [Contentful Images API parameters](https://www.contentful.com/developers/docs/references/images-api/)
to a local PNG or JPEG asset's `fields.file.url` on either the Delivery or
Preview listener. Transformations are enabled with the usual local file setup.
Foliolet serves registered local files. Remote asset URLs are returned as stored.

| Parameters | Result |
| --- | --- |
| `w`, `h` | Fit within one or both bounds, preserving aspect ratio and scaling down only. Each bound must be an integer from 1 to 4000. |
| `fit=fill` | With both bounds, center-crop to the requested frame. |
| `fit=pad` | With both bounds, fit the image inside the frame and center it, with transparent padding for PNG and white padding for JPEG. |
| `fm=jpg`, `fm=png` | Select the output format with or without resizing. By default, Foliolet uses the source format. |

For the 480 × 270 cover in the [Next.js seed](examples/nextjs/seed),
`?w=160&h=160` yields a 160 × 90 PNG. Adding `&fit=fill&fm=jpg` yields a
160 × 160 JPEG. Both explicit fit modes can upscale. With one bound, they
preserve aspect ratio and derive the other dimension. Fractional dimensions
are rounded to the nearest pixel with a minimum of one pixel. Re-encoding uses
the stored pixel orientation, drops metadata, and fills transparency with white
for JPEG output.

Other recognized Images API options, including `fm=webp` and additional `fit`
modes, are ignored with a warning that lists their parameter names. Invalid
dimensions, duplicate `w`, `h`, `fit`, or `fm`, and malformed encoding of these
parameters return HTTP 400. An unsupported or undecodable source returns 415
when a transformation is requested. The image limit is 4000 pixels per side
and 4 million pixels total for both source and output, with an additional
32 MiB source file limit. Requests exceeding these limits return 413.

With either dimension or a supported output format, `HEAD` reports the
selected representation's headers, byte ranges apply to its bytes, and
`Cache-Control: no-cache` requires revalidation with a byte-derived `ETag`.
Ordinary file responses use `Last-Modified` and support `HEAD` and byte ranges.

### Tags

In [a native seed](testdata/seeds/metadata-tags/seed.json), declare tags in
`seed.json` with `id` and `visibility`. Assign public IDs with `tags` on an
entry or asset. For `changed` resources, use `publishedTags` for the published
snapshot. Foliolet skips private tags.

REST collections support `metadata.tags.sys.id[in]`. Tag administration,
other metadata filters, GraphQL tag queries, and concept assignments are
unsupported. Management and Webhook metadata arrays are empty.

## Validate native seed fixtures

The [fixtures in `testdata/seeds`](testdata/seeds/) use a top-level
`$schema` property to associate each JSON file with the corresponding
[JSON Schema 2020-12 file](schemas/) on `main`. Foliolet ignores this
property when loading fixtures. To pin validation to a particular Foliolet
release, replace `main` in the URL with its release tag, such as `v0.2.1`.

For files without `$schema`, add these associations to
`.vscode/settings.json` and adjust the `fileMatch` paths to match your
fixture directories.

```json
{
  "json.schemas": [
    {
      "fileMatch": ["/fixtures/*/seed.json"],
      "url": "https://raw.githubusercontent.com/ykzts/foliolet/main/schemas/seed.schema.json"
    },
    {
      "fileMatch": ["/fixtures/*/entries/*.json"],
      "url": "https://raw.githubusercontent.com/ykzts/foliolet/main/schemas/entry.schema.json"
    },
    {
      "fileMatch": ["/fixtures/*/assets/*.json"],
      "url": "https://raw.githubusercontent.com/ykzts/foliolet/main/schemas/asset.schema.json"
    }
  ]
}
```

With [check-jsonschema](https://check-jsonschema.readthedocs.io/) installed,
run these commands from the repository root to check a fixture's manifest
(including inline entries and assets) and its standalone resource files.

```sh
schemas=https://raw.githubusercontent.com/ykzts/foliolet/main/schemas
fixture=testdata/seeds/populated
check-jsonschema --schemafile "$schemas/seed.schema.json" "$fixture/seed.json"
check-jsonschema --schemafile "$schemas/entry.schema.json" "$fixture"/entries/*.json
check-jsonschema --schemafile "$schemas/asset.schema.json" "$fixture"/assets/*.json
```

Run the standalone file checks for directories that contain JSON files.
The schemas check file structure, including locale-keyed fields and the
`publishedFields` snapshot required for `changed` resources.

Run Foliolet's check in CI before serving a native seed directory.

```sh
./foliolet validate-seed --seed testdata/seeds/editorial
```

Foliolet checks references to declared content types and locales across
files, duplicate resource IDs, and local asset files. It also applies
Management publication rules to published entry snapshots, including required
translations.
Failures exit with a nonzero status and report the entry ID, field path
(including the locale when applicable), and failed rule on standard error.
Delivery locale fallback does not satisfy a required translation. Entries with
unpublished edits are checked using `publishedFields`, and draft-only entries
are skipped. The command uses temporary in-memory state and needs no HTTP
listener. `serve` still loads seeds as before.

## Detect unpublished edits and missing translations

Use a server-side Management API read to determine an entry's publication
state. `sys.version` is the current Management version, used for write
checks. `sys.publishedVersion` is the Management version captured in the
current published snapshot. Publishing advances `sys.version` once, and
saving a draft advances it again without changing `sys.publishedVersion`.

| Entry state | Management `version` / `publishedVersion` | Delivery | Preview |
| --- | --- | --- | --- |
| Draft-only | `1` / absent | `404` | Draft, `revision: 0` |
| Published | `2` / `1` | Published snapshot, `revision: 1` | Same content, `revision: 1` |
| Changed after publishing | `3` / `1` | Published snapshot, `revision: 1` | Latest draft, `revision: 1` |

These example numbers follow a create, publish, and save sequence. Check for
an absent `publishedVersion` first, which means there is no live publication
(including after unpublishing). If it is present, `version === publishedVersion + 1`
means there are no unpublished saves, and `version > publishedVersion + 1`
means there are unpublished saves. Delivery and Preview can report the same
`sys.revision` and `sys.publishedVersion` because both describe the same last
publication even when Preview returns newer fields. Keep Management calls and
credentials on the server and return only the status your preview UI needs.

To try this with the [unpublished-edits fixture](testdata/seeds/unpublished-edits),
start Foliolet from the repository root with separate loopback listeners.

```sh
./foliolet serve --seed testdata/seeds/unpublished-edits \
  --addr 127.0.0.1:8780 --preview-addr 127.0.0.1:8781
```

In another terminal, read the same entry on each listener and through Management.

```sh
entry=/spaces/fixtures/environments/main/entries/intro
for port in 8780 8781; do
  curl -fsS "http://127.0.0.1:$port$entry?locale=en-GB"
  curl -fsS "http://127.0.0.1:$port$entry?locale=*"
done
curl -fsS -H 'Accept: application/vnd.contentful.management.v1+json' \
  "http://127.0.0.1:8780$entry"
```

| Listener | `fields.title` with `locale=en-GB` | `fields.title` with `locale=*` |
| --- | --- | --- |
| Delivery | `Original title` | `{"en-US":"Original title"}` |
| Preview | `Unpublished translation` | `{"en-US":"Edited title","en-GB":"Unpublished translation"}` |

Both listeners return `sys.revision: 1` and `sys.publishedVersion: 1`.
Management returns `sys.version: 3` and `sys.publishedVersion: 1`.

For a localized field, use `locale=*` or the Delivery SDK's
`client.withAllLocales.getEntry("intro")` on the appropriate listener. These
reads return the stored locale keys without fallback. Check key presence, for
example `Object.hasOwn(entry.fields.title ?? {}, "en-GB")`. The key is absent
in Delivery because the published `en-GB` title is missing and the single-locale
read falls back to `en-US`. The key is present in Preview because the draft has
an explicit `en-GB` value. `sys.locale` on a single-locale read identifies the
requested locale, regardless of which locale supplied each field's value.

Comparing displayed fields in one locale only tells you whether those values
differ. If an editor changes only `en-GB`, an `en-US` display can stay the same
in both APIs. A saved explicit translation can also equal the fallback text.
Use Management versions for entry-wide publication state and all-locale field
keys for translation presence in the snapshot your UI displays.

See the [Preview lifecycle and fixture tests](test/contract/preview.test.mjs),
the [Delivery fallback test](test/contract/delivery.test.mjs), and the
[Management publication tests](test/contract/publication.test.mjs).

### Full-text entry search

Pass `query` to a Delivery or Preview entry collection over HTTP or to the
Delivery SDK's `getEntries` method. Set `content_type` to restrict the search
to one model.

```js
const page = await client.getEntries({ query: "東京", locale: "ja", content_type: "article" });
```

Searchable fields are `Symbol`, `Text`, arrays of `Symbol`, and text nodes
in `RichText`. Omitted fields, link targets, URLs stored in Rich Text node
metadata, and other field types are excluded. Each field uses the requested
locale and its fallback chain. Missing translations fall back, while explicit
null or empty values stop fallback. Nonlocalized fields use the default
locale. With `locale=*`, matching uses the default locale and results can
include all translations. Delivery searches published versions and Preview
searches drafts. Matches determine `total` before pagination and `select`.

All search terms must match, and different terms may match different fields.
Text is lowercased and split into runs of Unicode letters, digits, and their
combining marks. In an unquoted term, the last word can match a word prefix
if that prefix is at least two characters. Double quotes require consecutive
whole words within one field or array item.
Terms with fewer than two searchable characters are ignored. A query without
any usable term returns `InvalidQuery`. For Japanese, punctuation can start
a new word, so `東京` matches `青い猫、東京の夏。` and `の夏` does not. There
is no dictionary-based segmentation or arbitrary substring matching.
Field-scoped `fields.<id>[match]` still searches one `Symbol` or `Text`
field and requires `content_type`.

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
