# Native seed format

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
arrays, `items` with a `type` and optional `linkType`. Entries reference a
declared content type with `contentType`.

Store resources inline in the manifest's `entries` and `assets` arrays or as
individual JSON objects in `entries/*.json` and `assets/*.json`. The `id` inside
each object identifies the resource. IDs must be unique within each kind
regardless of the filename or where the resource is declared. An entry and an
asset may share an ID. Files are read as a complete fixture before startup.

## Publication and metadata

| `status` | Current draft | Published snapshot | Default `sys.version` |
| --- | --- | --- | --- |
| Omitted or `draft` | `fields` | Absent | 1 |
| `published` | `fields` | Independent copy of `fields` | 2 |
| `changed` | `fields` | Required `publishedFields` | 3 |

Omitted `fields` gives an empty field map. Explicit `sys` metadata may override
defaults. `createdAt` defaults to `1970-01-01T00:00:00Z` and `updatedAt` to
`createdAt`. For a published snapshot, `publishedAt` defaults to `updatedAt`
and `firstPublishedAt` to `publishedAt`. Timestamp overrides use RFC 3339.
Snapshot `publishedVersion` and `revision` default to 1. With an explicit
`publishedVersion`, the automatic draft version is one greater for `published`
and two greater for `changed`. Explicit version overrides must agree with the
chosen state. Omitted values are independent of the wall clock and file order.

See the [empty](../testdata/seeds/empty/seed.json),
[populated](../testdata/seeds/populated/seed.json), and
[unpublished edits](../testdata/seeds/unpublished-edits/entries/intro.json)
fixtures.
