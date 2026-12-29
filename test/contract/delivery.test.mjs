import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { assertContractEqual, createClients, request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const fixture = (name) => fileURLToPath(new URL(`../../testdata/seeds/${name}/`, import.meta.url));

async function getJSON(baseURL, route, status = 200) {
  const result = await request(baseURL, route, {
    headers: { Authorization: "Bearer raw-offline-token" },
  });
  assert.equal(result.status, status, route);
  assert.match(result.headers.get("content-type"), /^application\/vnd\.contentful\.delivery\.v1\+json/);
  return result.json();
}

const toJSON = (value) => JSON.parse(JSON.stringify(value));

test("delivery clients read the published resource and collection routes", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { delivery } = createClients(baseURL);
  const entry = await getJSON(baseURL, `${scope}/entries/intro`);
  const asset = await getJSON(baseURL, `${scope}/assets/intro`);
  const entries = await getJSON(baseURL, `${scope}/entries`);
  const assets = await getJSON(baseURL, `${scope}/assets`);

  assert.deepEqual(await getJSON(baseURL, "/spaces/fixtures/entries/intro"), entry);
  assert.deepEqual(await getJSON(baseURL, "/spaces/fixtures/assets/intro"), asset);
  assert.deepEqual(await getJSON(baseURL, "/spaces/fixtures/entries"), entries);
  assert.deepEqual(await getJSON(baseURL, "/spaces/fixtures/assets"), assets);

  assert.equal(entry.sys.type, "Entry");
  assert.equal(entry.sys.locale, "en-US");
  assert.equal(entry.sys.space.sys.id, "fixtures");
  assert.equal(entry.sys.environment.sys.id, "main");
  assert.equal(entry.sys.contentType.sys.id, "article");
  assert.equal(entry.fields.title, "A tiny catalog");
  assert.equal(entry.fields.hero.sys.linkType, "Asset");
  assert.equal(asset.sys.type, "Asset");
  assert.equal(asset.fields.file.fileName, "sample.png");
  assert.deepEqual(asset.fields.file.details.image, { width: 1, height: 1 });

  for (const collection of [entries, assets]) {
    assert.equal(collection.sys.type, "Array");
    assert.equal(collection.total, 1);
    assert.equal(collection.skip, 0);
    assert.equal(collection.limit, 100);
    assert.deepEqual(collection.items.map((item) => item.sys.id), ["intro"]);
  }

  assertContractEqual(entry, await delivery.withoutLinkResolution.getEntry("intro"), toJSON);
  assertContractEqual(asset, await delivery.getAsset("intro"), toJSON);
  assertContractEqual(entries, await delivery.withoutLinkResolution.getEntries(), toJSON);
  assertContractEqual(assets, await delivery.getAssets(), toJSON);
  await getJSON(baseURL, `${scope}/entries/draft`, 404);
  await assert.rejects(delivery.getEntry("draft"), { message: "The resource could not be found." });
});

test("empty catalogs and unknown scopes return the appropriate delivery response", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("empty") });
  const { delivery } = createClients(baseURL);

  for (const route of ["entries", "assets"]) {
    const empty = await getJSON(baseURL, `${scope}/${route}`);
    assert.deepEqual(empty, { sys: { type: "Array" }, total: 0, skip: 0, limit: 100, items: [] });
  }
  assert.deepEqual((await delivery.getEntries()).items, []);
  assert.deepEqual((await delivery.getAssets()).items, []);
  await assert.rejects(delivery.getEntry("missing"), { message: "The resource could not be found." });
  await assert.rejects(delivery.getAsset("missing"), (error) => JSON.parse(error.message).status === 404);

  for (const route of [
    `${scope}/entries/missing`,
    `${scope}/assets/missing`,
    "/spaces/fixtures/environments/unknown/entries",
    "/spaces/unknown/environments/main/assets",
  ]) {
    const result = await getJSON(baseURL, route, 404);
    assert.deepEqual(result.sys, { type: "Error", id: "NotFound" });
  }
  const invalid = await getJSON(baseURL, `${scope}/entries?unsupported=yes`, 400);
  assert.deepEqual(invalid.sys, { type: "Error", id: "InvalidQuery" });
  assert.match(invalid.details.reason, /unsupported/);
  assert.equal((await getJSON(baseURL, `${scope}/assets?access_token=dummy`)).total, 0);
});

test("delivery reads a published snapshot when a newer draft exists", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("unpublished-edits") });
  const { delivery } = createClients(baseURL);
  const raw = await getJSON(baseURL, `${scope}/entries/intro`);
  assert.equal(raw.fields.title, "Original title");
  assert.equal(raw.sys.publishedVersion, 1);
  assert.equal(raw.sys.revision, 1);
  assertContractEqual(raw, await delivery.getEntry("intro"), toJSON);
  assertContractEqual(raw, (await delivery.getEntries()).items[0], toJSON);
});

test("explicit locales fall back per field for both entries and assets", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { delivery } = createClients(baseURL);
  const locale = "fr-CA";
  const query = { locale };
  const entry = await getJSON(baseURL, `${scope}/entries/intro?locale=${locale}`);
  const asset = await getJSON(baseURL, `${scope}/assets/intro?locale=${locale}`);
  const entries = await getJSON(baseURL, `${scope}/entries?locale=${locale}`);
  const assets = await getJSON(baseURL, `${scope}/assets?locale=${locale}`);

  assert.equal(entry.sys.locale, locale);
  assert.equal(entry.fields.title, "A tiny catalogue");
  assert.equal(entry.fields.summary, "");
  assert.equal(entry.fields.rank, 0);
  assert.equal(entry.fields.featured, false);
  assert.equal(entry.fields.note, null);
  assert.equal(entry.fields.hero.sys.id, "intro-gb");
  assert.equal(asset.sys.locale, locale);
  assert.equal(asset.fields.title, "Sample photograph");
  assert.equal(asset.fields.file.fileName, "sample.png");

  assertContractEqual(entry, await delivery.getEntry("intro", query), toJSON);
  assertContractEqual(asset, await delivery.getAsset("intro", query), toJSON);
  assertContractEqual(entries, await delivery.getEntries(query), toJSON);
  assertContractEqual(assets, await delivery.getAssets(query), toJSON);

  const error = await getJSON(baseURL, `${scope}/entries?locale=de-DE`, 400);
  assert.deepEqual(error.sys, { type: "Error", id: "UnknownLocale" });
  assert.equal(error.details.locale, "de-DE");
});

test("fields that are not localized use the default locale without a fallback", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("not-localized") });
  const { delivery } = createClients(baseURL);
  const client = delivery.withoutLinkResolution;
  const locale = "de";

  const entry = await getJSON(baseURL, `${scope}/entries/first?locale=${locale}`);
  assert.equal(entry.sys.locale, locale);
  assert.deepEqual(entry.fields, {
    slug: "s1",
    rank: 2,
    related: { sys: { type: "Link", linkType: "Entry", id: "target" } },
  });
  assertContractEqual(entry, await client.getEntry("first", { locale }), toJSON);

  const entries = await getJSON(baseURL, `${scope}/entries?locale=${locale}`);
  assert.deepEqual(entries.items.find((item) => item.sys.id === "first"), entry);
  assertContractEqual(entries, await client.getEntries({ locale }), toJSON);

  const query = { content_type: "article", locale, "fields.slug": "s1" };
  const filtered = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`);
  assert.deepEqual(filtered.items, [entry]);
  assert.deepEqual(filtered.includes.Entry.map((item) => [item.sys.id, item.fields]), [
    ["target", { name: "Target" }],
  ]);
  assert.equal(Object.hasOwn(filtered, "errors"), false);
  assertContractEqual(filtered, await client.getEntries(query), toJSON);

  const ids = async (options) => (await client.getEntries({
    content_type: "article", locale, ...options,
  })).items.map((item) => item.sys.id);
  assert.deepEqual(await ids({ order: "fields.rank" }), ["second", "first", "third"]);
  assert.deepEqual(await ids({ "fields.rank[gte]": 2 }), ["first", "third"]);
  assert.deepEqual(await ids({ "fields.slug[exists]": true }), ["first", "second"]);
  assert.deepEqual(await ids({ "fields.title[exists]": true }), ["second"]);

  // Values stored for other locales are neither returned nor searched.
  const [second, third] = await Promise.all(["second", "third"].map((id) => (
    getJSON(baseURL, `${scope}/entries/${id}?locale=${locale}`)
  )));
  assert.deepEqual(second.fields, { title: "Zweiter", slug: "s2", rank: 1 });
  assert.deepEqual(third.fields, { rank: 3 });
  assert.deepEqual(await ids({ "fields.slug[in]": ["s2-de", "s3-de"] }), []);
});

test("all locales omit other locales' values of fields that are not localized", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("not-localized") });
  const { delivery } = createClients(baseURL);
  const client = delivery.withAllLocales.withoutLinkResolution;

  const [second, third] = await Promise.all(["second", "third"].map((id) => (
    getJSON(baseURL, `${scope}/entries/${id}?locale=*`)
  )));
  assert.deepEqual(second.fields, {
    title: { "en-US": "Second", de: "Zweiter" },
    slug: { "en-US": "s2" },
    rank: { "en-US": 1 },
  });
  assert.deepEqual(third.fields, { rank: { "en-US": 3 } });
  assertContractEqual(second, await client.getEntry("second"), toJSON);

  // The omitted link of the second entry is neither followed nor reported.
  const query = { content_type: "article" };
  const entries = await getJSON(baseURL, `${scope}/entries?content_type=article&locale=*`);
  assert.deepEqual(entries.items.slice(1), [second, third]);
  assert.deepEqual(entries.includes.Entry.map((item) => [item.sys.id, item.fields]), [
    ["target", { name: { "en-US": "Target" }, summary: { "en-US": "Not translated" } }],
  ]);
  assert.equal(Object.hasOwn(entries, "errors"), false);
  assertContractEqual(entries, await client.getEntries(query), toJSON);

  const selected = await client.getEntries({ ...query, select: ["fields.slug"] });
  assert.deepEqual(toJSON(selected.items).map((item) => item.fields), [
    { slug: { "en-US": "s1" } }, { slug: { "en-US": "s2" } }, undefined,
  ]);
});

test("all locales preserve stored maps and omit sys.locale", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { delivery } = createClients(baseURL);
  const client = delivery.withAllLocales.withoutLinkResolution;
  const entry = await getJSON(baseURL, `${scope}/entries/intro?locale=*`);
  const asset = await getJSON(baseURL, `${scope}/assets/intro?locale=*`);
  const entries = await getJSON(baseURL, `${scope}/entries?locale=*`);
  const assets = await getJSON(baseURL, `${scope}/assets?locale=*`);

  assert.equal(Object.hasOwn(entry.sys, "locale"), false);
  assert.equal(Object.hasOwn(asset.sys, "locale"), false);
  assert.deepEqual(entry.fields.title, { "en-US": "A tiny catalog", "en-GB": "A tiny catalogue" });
  assert.deepEqual(entry.fields.featured, { "en-US": true, "fr-CA": false });
  assert.deepEqual(asset.fields.title, { "en-US": "Sample image", "en-GB": "Sample photograph" });
  assert.deepEqual(Object.keys(asset.fields.file), ["en-US"]);
  assertContractEqual(entry, await client.getEntry("intro"), toJSON);
  assertContractEqual(asset, await client.getAsset("intro"), toJSON);
  assertContractEqual(entries, await client.getEntries(), toJSON);
  assertContractEqual(assets, await client.getAssets(), toJSON);
});

test("fallback and all-locales responses omit a draft-only translation", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("unpublished-edits") });
  const { delivery } = createClients(baseURL);
  const raw = await getJSON(baseURL, `${scope}/entries/intro?locale=en-GB`);
  assert.equal(raw.fields.title, "Original title");
  assertContractEqual(raw, await delivery.getEntry("intro", { locale: "en-GB" }), toJSON);

  const all = await getJSON(baseURL, `${scope}/entries/intro?locale=*`);
  assert.deepEqual(all.fields.title, { "en-US": "Original title" });
  assertContractEqual(all, (await delivery.withAllLocales.getEntries()).items[0], toJSON);
});

test("link includes follow the selected page, depth, and locale", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("linked") });
  const path = `${scope}/entries?sys.id=root`;
  const off = await getJSON(baseURL, `${path}&include=0`);
  const shallow = await getJSON(baseURL, path);
  const deep = await getJSON(baseURL, `${path}&include=2`);

  assert.equal(Object.hasOwn(off, "includes"), false);
  assert.equal(Object.hasOwn(off, "errors"), false);
  assert.deepEqual(shallow.items, off.items);
  assert.deepEqual(shallow.includes.Entry.map((item) => item.sys.id), ["child"]);
  assert.deepEqual(shallow.includes.Asset.map((item) => item.sys.id), ["root"]);
  assert.deepEqual(shallow.errors.map(({ details }) => details.id), ["missing", "draft"]);
  assert.deepEqual(deep.includes.Entry.map((item) => item.sys.id), ["child", "grandchild"]);
  assert.deepEqual(deep.includes.Asset.map((item) => item.sys.id), ["root", "other-image"]);
  assert.deepEqual(deep.errors, [
    ["Entry", "missing"], ["Entry", "draft"], ["Asset", "missing-image"], ["Asset", "draft-image"],
  ].map(([linkType, id]) => ({
    sys: { type: "error", id: "notResolvable" },
    details: { type: "Link", linkType, id },
  })));

  const allEntries = await getJSON(baseURL, `${scope}/entries`);
  assert.equal(Object.hasOwn(allEntries.includes, "Entry"), false);
  assert.deepEqual(allEntries.includes.Asset.map((item) => item.sys.id), ["other-image", "root"]);

  const regional = await getJSON(baseURL, `${path}&locale=en-GB`);
  assert.deepEqual(regional.includes.Entry.map((item) => item.sys.id), ["regional"]);
  assert.deepEqual(regional.includes.Asset.map((item) => item.sys.id), ["root"]);
  const allLocales = await getJSON(baseURL, `${path}&locale=*`);
  assert.deepEqual(allLocales.includes.Entry.map((item) => item.sys.id).sort(), ["child", "regional"]);

  for (const query of ["include=-1", "include=11", "include=1.5", "include=1&include=2"]) {
    const invalid = await getJSON(baseURL, `${path}&${query}`, 400);
    assert.equal(invalid.sys.id, "InvalidQuery");
  }
  await getJSON(baseURL, `${scope}/assets?include=1`, 400);
  await getJSON(baseURL, `${scope}/entries/root?include=1`, 400);
});

test("SDK link modifiers preserve, resolve, or drop the appropriate links", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("linked") });
  const { delivery } = createClients(baseURL);

  const off = await delivery.getEntry("root", { include: 0 });
  assert.equal(off.fields.hero.sys.type, "Link");
  assert.equal(off.fields.related[0].sys.type, "Link");

  const shallow = await delivery.getEntry("root");
  assert.equal(shallow.fields.hero.sys.type, "Asset");
  assert.equal(shallow.fields.related[0].sys.id, "child");
  assert.equal(shallow.fields.related[0].fields.related[0].sys.type, "Link");
  const another = await delivery.getEntry("another");
  assert.equal(another.fields.related[0].fields.hero.sys.type, "Asset");

  const deep = await delivery.getEntry("root", { include: 3 });
  const child = deep.fields.related[0];
  const grandchild = child.fields.related[0];
  assert.equal(child.fields.hero, deep.fields.hero);
  assert.equal(grandchild.sys.id, "grandchild");
  assert.equal(grandchild.fields.related[0], deep);
  assert.equal(deep.fields.related[1].sys.id, "missing");

  const raw = await getJSON(baseURL, `${scope}/entries?sys.id=root&include=3`);
  const unresolved = await delivery.withoutLinkResolution.getEntries({ "sys.id": "root", include: 3 });
  assertContractEqual(raw, unresolved, toJSON);
  const resolved = await delivery.withoutUnresolvableLinks.getEntry("root", { include: 3 });
  assert.deepEqual(resolved.fields.related.map((item) => item.sys.id), ["child"]);
  assert.equal(resolved.fields.related[0].fields.related[0].fields.related[0], resolved);
});

test("field filters use the selected locale and typed published values", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  const slugQuery = { content_type: "article", locale: "en-GB", "fields.slug": "catalogue" };
  const slug = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(slugQuery)}`);
  assert.deepEqual(slug.items.map((item) => item.sys.id), ["beta"]);
  assertContractEqual(slug, await delivery.getEntries(slugQuery), toJSON);
  assert.equal((await delivery.getEntries({ ...slugQuery, locale: "en-US" })).total, 0);
  assert.deepEqual((await delivery.getEntries({
    content_type: "article", locale: "en-GB", "fields.slug[in]": ["catalogue", "guide"],
  })).items.map((item) => item.sys.id), ["beta", "delta"]);

  const combined = await delivery.getEntries({
    content_type: "article",
    "fields.rank[gte]": 20,
    "fields.score[lt]": 3.1,
    "fields.released[gte]": "2025-01-31T19:00:00-05:00",
    "fields.featured": false,
    "fields.note[exists]": false,
  });
  assert.equal(combined.total, 1);
  assert.deepEqual(combined.items.map((item) => item.sys.id), ["gamma"]);
  const present = await delivery.getEntries({ content_type: "article", "fields.note[exists]": true });
  assert.deepEqual(present.items.map((item) => item.sys.id), ["beta"]);
});

test("default entry order uses the last publication and breaks ties by ID across pages", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery, management } = createClients(baseURL);
  const query = { content_type: "article", limit: 2 };
  const ids = (page) => page.items.map(({ sys }) => sys.id);

  const first = await delivery.getEntries(query);
  const second = await delivery.getEntries({ ...query, skip: 2 });
  assert.deepEqual(ids(first), ["gamma", "beta"]);
  assert.deepEqual(ids(second), ["delta", "alpha"]);
  assert.deepEqual([first.total, second.total], [4, 4]);
  assert.deepEqual(ids(await delivery.getEntries({ ...query, order: ["sys.id"] })), ["alpha", "beta"]);

  const params = { entryId: "alpha" };
  const alpha = await management.entry.get(params);
  alpha.fields.slug["en-US"] = "edited";
  const draft = await management.entry.update(params, alpha);
  assert.deepEqual(ids(await delivery.getEntries(query)), ["gamma", "beta"]);
  assert.deepEqual(ids(await delivery.getEntries({ ...query, skip: 2 })), ["delta", "alpha"]);

  await management.entry.publish(params, draft);
  assert.deepEqual(ids(await delivery.getEntries(query)), ["alpha", "gamma"]);
  assert.deepEqual(ids(await delivery.getEntries({ ...query, skip: 2 })), ["beta", "delta"]);
});

test("default asset order uses the last publication before pagination", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  const page = await delivery.getAssets({ limit: 1 });
  assert.deepEqual(page.items.map(({ sys }) => sys.id), ["zeta"]);
  assert.equal(page.total, 2);
});

test("multi-key ordering is stable across pages and includes follow the returned page", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  const query = { content_type: "article", order: ["-fields.rank", "fields.score"], limit: 2 };
  const first = await delivery.getEntries(query);
  const second = await delivery.getEntries({ ...query, skip: 2 });
  const empty = await delivery.getEntries({ ...query, skip: 4 });
  assert.deepEqual(first.items.map((item) => item.sys.id), ["beta", "delta"]);
  assert.deepEqual(second.items.map((item) => item.sys.id), ["gamma", "alpha"]);
  assert.deepEqual(empty.items, []);
  assert.deepEqual([first.total, second.total, empty.total], [4, 4, 4]);
  assert.deepEqual([first.skip, second.skip, empty.skip], [0, 2, 4]);

  const linked = await startFoliolet(t, { seedDirectory: fixture("linked") });
  const page = await getJSON(linked.baseURL, `${scope}/entries?order=sys.id&limit=1`);
  assert.deepEqual(page.items.map((item) => item.sys.id), ["another"]);
  assert.deepEqual(page.includes.Entry.map((item) => item.sys.id), ["child"]);
  assert.deepEqual(page.includes.Asset.map((item) => item.sys.id), ["other-image", "root"]);
});

test("invalid filters, orders, and pagination fail explicitly", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  for (const query of [
    { "fields.slug": "catalog" },
    { content_type: "missing", "fields.slug": "catalog" },
    { content_type: "article", "fields.unknown[exists]": true },
    { "fields.slug[match]": "catalog" },
    { content_type: "article", "fields.slug[matches]": "catalog" },
    { content_type: "article", "fields.rank[gte]": "not a number" },
    { content_type: "article", "fields.released[lt]": "not a date" },
    { order: "fields.slug" },
    { order: "sys.unknown" },
    { skip: -1 },
    { limit: 1001 },
  ]) {
    const response = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`, 400);
    assert.equal(response.sys.id, "InvalidQuery");
  }
  await assert.rejects(delivery.getEntries({ content_type: "article", "fields.rank[gte]": "bad" }),
    (error) => error.name === "InvalidQuery" && JSON.parse(error.message).status === 400);
});

// Runs a query through raw HTTP and the SDK and returns the matching IDs.
async function findIDs(baseURL, delivery, query, type = "entries") {
  const raw = await getJSON(baseURL, `${scope}/${type}?${new URLSearchParams(query)}`);
  const client = delivery.withoutLinkResolution;
  const result = await (type === "assets" ? client.getAssets(query) : client.getEntries(query));
  assertContractEqual(raw, result, toJSON);
  const ids = raw.items.map((item) => item.sys.id);
  if (!("limit" in query)) assert.equal(raw.total, ids.length);
  return ids;
}

test("direct link ID filters compare the stored entry link", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("reference-search") });
  const { delivery } = createClients(baseURL);
  const find = (query) => findIDs(baseURL, delivery, { content_type: "article", include: 0, order: "sys.id", ...query });

  assert.deepEqual(await find({ "fields.author.sys.id": "ada" }), ["ada-first", "ada-second"]);
  assert.deepEqual(await find({ "fields.author.sys.id": "bea" }), ["bea-story"]);
  assert.deepEqual(await find({ "fields.author.sys.id[in]": "unpublished,missing" }), ["draft-link", "missing-link"]);
  assert.deepEqual(await find({ "fields.author.sys.id[nin]": "ada,bea,unpublished,missing" }), ["without-author", "wrong-type"]);
  assert.deepEqual(await find({ "fields.author.sys.id": "ada", locale: "cy" }), ["ada-first", "bea-story"]);
  assert.deepEqual(await find({ "fields.author.sys.id[exists]": false, locale: "cy" }), ["ada-second", "without-author"]);
});

test("reference searches use published target fields, locale fallback, and pre-page totals", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("reference-search") });
  const { delivery } = createClients(baseURL);
  const query = {
    content_type: "article", include: 0, order: "sys.id", "fields.author.sys.contentType.sys.id": "author",
  };
  const find = (filters) => findIDs(baseURL, delivery, { ...query, ...filters });

  assert.deepEqual(await find({ "fields.author.fields.slug": "ada" }), ["ada-first", "ada-second"]);
  assert.deepEqual(await find({ "fields.author.fields.slug": "bea" }), ["bea-story"]);
  assert.deepEqual(await find({ "fields.author.fields.slug": "ada-draft" }), []);
  assert.deepEqual(await find({ "fields.author.fields.slug[ne]": "ada" }), ["bea-story"]);
  assert.deepEqual(await find({ "fields.author.fields.bio[exists]": false }), ["ada-first", "ada-second", "bea-story"]);
  assert.deepEqual(await find({ "fields.author.fields.slug": "ada-uk", locale: "cy" }), ["ada-first", "bea-story"]);
  assert.deepEqual(await find({ "fields.author.fields.name.short": "Ada", locale: "cy" }), ["ada-first", "bea-story"]);
  const allLocales = { ...query, "fields.author.fields.slug": "ada" };
  const allLocalesRaw = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams({ ...allLocales, locale: "*" })}`);
  assert.deepEqual(allLocalesRaw.items.map((item) => item.sys.id), ["ada-first", "ada-second"]);
  assertContractEqual(allLocalesRaw, await delivery.withAllLocales.withoutLinkResolution.getEntries(allLocales), toJSON);
  assert.deepEqual(await find({
    "fields.author.fields.tags[all]": "go,web",
    "fields.author.fields.rank[gte]": 5,
    "fields.editor.profile.sys.contentType.sys.id": "author",
    "fields.editor.profile.fields.slug": "bea",
    "fields.reviewer.sys.id": "ada",
  }), ["ada-first"]);

  const page = { ...query, "fields.author.fields.slug": "ada", select: "sys.id,sys.type,fields.title", skip: 1, limit: 1 };
  const raw = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(page)}`);
  assert.equal(raw.total, 2);
  assert.deepEqual(raw.items, [{ sys: { id: "ada-second", type: "Entry" }, fields: { title: "Second" } }]);
  assert.equal(Object.hasOwn(raw, "includes"), false);
  assert.equal(Object.hasOwn(raw, "errors"), false);
  assertContractEqual(raw, await delivery.withoutLinkResolution.getEntries(page), toJSON);

  const withInclude = await delivery.getEntries({ ...query, "fields.author.fields.slug": "ada", include: 1 });
  assert.equal(withInclude.total, 2);
  assert.deepEqual(withInclude.items.map((item) => item.fields.author.sys.id), ["ada", "ada"]);
});

test("reference searches reject invalid models, paths, and operators before paging", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("reference-search") });
  const { delivery } = createClients(baseURL);
  const targetType = { "fields.author.sys.contentType.sys.id": "author" };
  const valid = { ...targetType, "fields.author.fields.slug": "ada" };
  for (const [type, params] of [
    ["entries", { "fields.author.sys.id": "ada" }],
    ["entries", { ...valid, content_type: "unknown" }],
    ["assets", { "fields.author.sys.id": "ada" }],
    ...[
      { "fields.author.fields.slug": "ada" },
      { ...valid, "fields.author.sys.contentType.sys.id": "unknown" },
      { "fields.author.sys.contentType.sys.id[in]": "author,other" },
      { ...targetType, "fields.author.fields.unknown": "ada" },
      { ...targetType, "fields.author.fields.rank[gt]": "invalid" },
      { ...targetType, "fields.author.fields.bio": "ada" },
      { ...targetType, "fields.author.fields.slug[all]": "ada" },
      { ...targetType, "fields.author.fields.rank[match]": "ada" },
      { ...targetType, "fields.author.sys.id[match]": "ada" },
      { ...targetType, "fields.author.fields.mentor.fields.slug": "ada" },
      { ...targetType, "fields.author.sys.revision": 1 },
      { "fields.author.sys.id": "bad/id" },
      { "fields.author.sys.id[gt]": "ada" },
      { "fields.authors.sys.id": "ada" },
      { "fields.portrait.sys.id": "ada" },
      { "fields.title.sys.id": "ada" },
      { "fields.authors.sys.contentType.sys.id": "author", "fields.authors.fields.slug": "ada" },
      { "fields.portrait.sys.contentType.sys.id": "author", "fields.portrait.fields.slug": "ada" },
      { order: "fields.author.sys.id" },
      {
        ...valid,
        "fields.editor.profile.sys.contentType.sys.id": "author",
        "fields.editor.profile.fields.slug": "bea",
        "fields.reviewer.sys.contentType.sys.id": "author",
        "fields.reviewer.fields.slug": "ada",
      },
    ].map((query) => ["entries", { content_type: "article", ...query }]),
  ]) {
    const query = new URLSearchParams({ ...params, "sys.id": "nonexistent", limit: 0 });
    assert.equal((await getJSON(baseURL, `${scope}/${type}?${query}`, 400)).sys.id, "InvalidQuery");
  }
  await assert.rejects(delivery.getEntries({ content_type: "article", "fields.author.fields.slug": "ada" }),
    (error) => error.name === "InvalidQuery" && JSON.parse(error.message).status === 400);
});

test("delivery filters and orders Symbol fields and checks Text field presence", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  const find = (query) => findIDs(baseURL, delivery, { content_type: "article", ...query });

  assert.deepEqual(await find({ "fields.slug": "catalog" }), ["beta"]);
  assert.deepEqual(await find({ order: "fields.slug" }), ["beta", "delta", "alpha", "gamma"]);
  assert.deepEqual(await find({ "fields.body[exists]": true }), ["beta"]);
  assert.deepEqual(await find({ "fields.body[exists]": false }), ["gamma", "delta", "alpha"]);
});

test("delivery rejects Text value filters and sort keys even without matches", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);
  const article = { content_type: "article" };
  assert.deepEqual(await findIDs(baseURL, delivery, { ...article, "sys.id": "missing" }), []);

  for (const options of [
    { "fields.body": "catalog" },
    { "fields.body[ne]": "catalog" },
    { "fields.body[in]": "catalog,guide" },
    { "fields.body[nin]": "catalog,guide" },
    { order: "fields.body" },
    { order: "-fields.body" },
    { order: "fields.slug,fields.body" },
    { order: "fields.slug,-fields.body" },
    { "sys.id": "missing", "fields.body": "catalog" },
    { "sys.id": "missing", order: "fields.slug,-fields.body" },
  ]) {
    const query = { ...article, ...options };
    const response = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`, 400);
    assert.deepEqual(response.sys, { type: "Error", id: "InvalidQuery" });
    await assert.rejects(delivery.getEntries(query),
      (error) => error.name === "InvalidQuery" && JSON.parse(error.message).status === 400,
      JSON.stringify(query));
  }
});

test("full-text search on a field matches words in the selected locale", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("text-search") });
  const { delivery } = createClients(baseURL);
  const find = (query) => findIDs(baseURL, delivery, { content_type: "article", order: "sys.id", include: 0, ...query });

  for (const [query, expected] of [
    // "Discontent" contains the term but has no word that starts with it.
    [{ "fields.title[match]": "content" }, ["cat"]],
    [{ "fields.title[match]": "released" }, ["edited"]],
    [{ "fields.body[match]": "cat" }, ["cat", "caterpillar", "discontent"]],
    [{ "fields.body[match]": "SUMMER cat" }, ["cat", "caterpillar"]],
    [{ "fields.body[match]": '"my cat"' }, ["cat", "discontent"]],
    [{ "fields.body[match]": '"my cat is blue" summer' }, ["cat"]],
    [{ "fields.body[match]": "content" }, []],
    [{ "fields.body[match]": "blue", "fields.title[match]": "garden" }, ["caterpillar"]],
    [{ "fields.code[match]": "lo-master" }, ["cat"]],

    // A missing translation falls back, but null and empty values do not.
    [{ "fields.title[match]": "コンテンツ", locale: "ja" }, ["cat"]],
    [{ "fields.title[match]": "管理", locale: "ja" }, []],
    [{ "fields.title[match]": "コンテンツ" }, []],
    [{ "fields.title[match]": "garden", locale: "ja" }, ["caterpillar"]],
    [{ "fields.title[match]": "content", locale: "ja" }, []],
    [{ "fields.title[match]": "discontent", locale: "ja" }, []],
    [{ "fields.body[match]": "東京 青い", locale: "ja" }, ["cat"]],
    [{ "fields.body[match]": "blue", locale: "ja" }, ["caterpillar"]],
    [{ "fields.code[match]": "ignored", locale: "ja" }, []],
    [{ "fields.code[match]": "master", locale: "ja" }, ["cat"]],

    [{ "fields.related.sys.contentType.sys.id": "article", "fields.related.fields.body[match]": "cat" }, ["caterpillar"]],
  ]) {
    assert.deepEqual(await find(query), expected, JSON.stringify(query));
  }

  const allLocales = { content_type: "article", "fields.title[match]": "content" };
  const everyLocale = await delivery.withAllLocales.getEntries(allLocales);
  assert.deepEqual(everyLocale.items.map((item) => item.sys.id), ["cat"]);
  assert.equal(everyLocale.items[0].fields.title.ja, "コンテンツ管理の基本");
});

test("full-text search applies before paging and without selecting the field", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("text-search") });
  const { delivery } = createClients(baseURL);
  const query = {
    content_type: "article", "fields.body[match]": "cat", order: "sys.id", select: "sys.id,sys.type,fields.title", skip: 1, limit: 1,
  };
  const raw = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`);
  assert.equal(raw.total, 3);
  assert.deepEqual(raw.items, [{ sys: { id: "caterpillar", type: "Entry" }, fields: { title: "Garden" } }]);
  assertContractEqual(raw, await delivery.getEntries(query), toJSON);
});

test("global query searches entry text before projection and paging", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("text-search") });
  const { delivery } = createClients(baseURL);
  const find = (query) => findIDs(baseURL, delivery, { order: "sys.id", include: 0, ...query });
  for (const [query, expected] of [
    [{ query: "MODEL blue" }, ["cat"]],
    [{ query: "content" }, ["cat"]],
    [{ query: '"modeling my"' }, []],
    [{ query: 'illustrated "pocket guide"' }, ["cat"]],
    [{ query: "meadow birdwatch" }, ["cat"]],
    [{ query: '"wildlife birdwatching"' }, []],
    [{ query: "blue" }, ["cat", "caterpillar", "discontent", "field-guide"]],
    [{ query: "blue", content_type: "article", "fields.title[match]": "garden" }, ["caterpillar"]],
    [{ query: "blue", content_type: "article", "fields.title": "Garden" }, ["caterpillar"]],
    [{ query: "blue", content_type: "article", order: "fields.title" }, ["cat", "discontent", "caterpillar"]],
    [{ query: "東京", content_type: "article", locale: "ja" }, ["cat"]],
    [{ query: "東京、京都", locale: "ja" }, []],
    [{ query: "東京 京都", locale: "ja" }, ["cat"]],
    [{ query: "京都", locale: "ja" }, ["cat"]],
    [{ query: "地図", locale: "ja" }, []],
    [{ query: "garden blue", locale: "ja" }, ["caterpillar"]],
    [{ query: "東京", locale: "ja-JP" }, ["cat"]],
    [{ query: "garden blue", locale: "ja-JP" }, ["caterpillar"]],
    [{ query: "blue", locale: "ja", content_type: "article" }, ["caterpillar"]],
    [{ query: "discontent", locale: "ja" }, []],
    [{ query: "illustrated", locale: "ja" }, []],
    [{ query: "master", locale: "ja" }, ["cat"]],
    [{ query: "ignored", locale: "ja" }, []],
    ...["hiddenword", "urlword", "objectword", "42"].map((query) => [{ query }, []]),
  ]) {
    assert.deepEqual(await find(query), expected, JSON.stringify(query));
  }

  const rawAllLocales = await getJSON(baseURL, `${scope}/entries?query=illustrated&locale=*&include=0`);
  const sdkAllLocales = await delivery.withAllLocales.getEntries({ query: "illustrated", include: 0 });
  assert.equal(rawAllLocales.total, 1);
  assert.deepEqual(Object.keys(rawAllLocales.items[0].fields.document).sort(), ["en-US", "ja"]);
  assertContractEqual(rawAllLocales, sdkAllLocales, toJSON);
  assert.equal((await delivery.withAllLocales.getEntries({ query: "京都" })).total, 0);

  for (const [type, total] of [[{}, 4], [{ content_type: "article" }, 3]]) {
    const query = {
      ...type, query: "blue", order: "sys.id", select: "sys.id,sys.type", skip: 1, limit: 1,
    };
    const raw = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`);
    assert.equal(raw.total, total);
    assert.deepEqual(raw.items, [{ sys: { id: "caterpillar", type: "Entry" } }]);
    assertContractEqual(raw, await delivery.getEntries(query), toJSON);
  }
});

test("full-text search rejects other fields, models, and empty searches", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("text-search") });
  const { delivery } = createClients(baseURL);
  for (const query of [
    { "fields.body[match]": "cat" },
    { content_type: "unknown", "fields.body[match]": "cat" },
    { content_type: "article", "fields.unknown[match]": "cat" },
    { content_type: "article", "fields.tags[match]": "content" },
    { content_type: "article", "fields.rank[match]": "10" },
    { content_type: "article", "fields.document[match]": "cat" },
    { content_type: "article", "fields.related[match]": "cat" },
    { content_type: "article", "fields.related.sys.id[match]": "cat" },
    { content_type: "article", "sys.id[match]": "cat" },
    { content_type: "article", "sys.createdAt[match]": "2024" },
    { content_type: "article", "fields.body[match]": "" },
    { content_type: "article", "fields.body[match]": "a" },
    { query: "" },
    { query: "a !" },
  ]) {
    const params = { ...query, limit: 0 };
    const response = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(params)}`, 400);
    assert.equal(response.sys.id, "InvalidQuery", JSON.stringify(query));
    await assert.rejects(delivery.getEntries(params), { name: "InvalidQuery" }, JSON.stringify(query));
  }
  await getJSON(baseURL, `${scope}/assets?${new URLSearchParams({ "fields.title[match]": "cat" })}`, 400);
  await getJSON(baseURL, `${scope}/assets?query=cat`, 400);
  await getJSON(baseURL, `${scope}/entries/cat?query=cat`, 400);
  await getJSON(baseURL, `${scope}/entries?query=blue&query=cat`, 400);
});

test("exclusion filters apply to system and scalar fields", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("tags") });
  const { delivery } = createClients(baseURL);
  for (const [query, expected] of [
    [{ "sys.id[ne]": "all" }, ["changed", "empty", "missing", "null", "some"]],
    [{ "sys.id[nin]": ["all", "empty", "unknown"] }, ["changed", "missing", "null", "some"]],
    [{ "sys.id[ne]": "all", "sys.id[nin]": ["null", "some"] }, ["changed", "empty", "missing"]],
    [{ "sys.id": "all", "sys.id[ne]": "all" }, []],
    [{ "sys.revision[ne]": 1 }, []],
    [{ "sys.createdAt[nin]": ["2025-01-01"] }, ["all", "changed", "empty", "missing", "null", "some"]],
  ]) {
    assert.deepEqual(await findIDs(baseURL, delivery, query), expected, JSON.stringify(query));
  }
  assert.deepEqual(await findIDs(baseURL, delivery, { "sys.id[ne]": "one" }, "assets"), ["two"]);
  assert.deepEqual(await findIDs(baseURL, delivery, { "sys.id[nin]": ["one", "two"] }, "assets"), []);

  for (const [query, expected] of [
    [{ "fields.slug[ne]": "color" }, ["changed", "empty", "missing", "null", "some"]],
    [{ "fields.slug[ne]": "color", locale: "en-GB" }, ["all", "changed", "empty", "missing", "null", "some"]],
    [{ "fields.slug[nin]": ["colour", "some"], locale: "en-GB" }, ["changed", "empty", "missing", "null"]],
    [{ "fields.slug[ne]": "live" }, ["all", "empty", "missing", "null", "some"]],
    [{ "fields.slug[ne]": "draft", "fields.slug[exists]": true }, ["all", "changed", "empty", "null", "some"]],
    [{ "fields.rank[ne]": 2 }, ["all", "empty", "missing", "null"]],
    [{ "fields.rank[nin]": [1, 2] }, ["empty", "missing", "null"]],
    [{ "fields.released[ne]": "2025-01-01T00:00:00Z" }, ["changed", "empty", "missing", "null", "some"]],
    [{ "fields.featured[ne]": true }, ["changed", "empty", "missing", "null", "some"]],
  ]) {
    assert.deepEqual(await findIDs(baseURL, delivery, { content_type: "article", ...query }), expected,
      JSON.stringify(query));
  }
});

test("array filters compare the items of the selected locale", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("tags") });
  const { delivery } = createClients(baseURL);
  const find = (query) => findIDs(baseURL, delivery, { content_type: "article", ...query });
  for (const [query, expected] of [
    [{ "fields.tags": "go" }, ["all", "some"]],
    [{ "fields.tags": "GO" }, []],
    [{ "fields.tags[in]": ["web", "news"] }, ["all", "changed"]],
    [{ "fields.tags[all]": ["go", "web"] }, ["all"]],
    [{ "fields.tags[all]": ["go"] }, ["all", "some"]],
    [{ "fields.tags[ne]": "go" }, ["changed", "empty", "missing", "null"]],
    // One unlisted item is enough, so "all" matches through "news".
    [{ "fields.tags[nin]": ["go", "web"] }, ["all", "changed", "missing", "null"]],
    [{ "fields.tags[nin]": ["go", "web", "news"] }, ["missing", "null"]],
    [{ "fields.tags[ne]": "go", "fields.tags[exists]": true }, ["changed", "empty", "null"]],
    [{ "fields.related[exists]": false, "fields.tags[ne]": "news" }, ["empty", "missing", "null", "some"]],
  ]) {
    assert.deepEqual(await find(query), expected, JSON.stringify(query));
  }

  const british = { locale: "en-GB" };
  assert.deepEqual(await find({ ...british, "fields.tags[all]": ["go"] }), ["some"]);
  assert.deepEqual(await find({ ...british, "fields.tags[ne]": "news" }), ["empty", "missing", "null", "some"]);
  const everyLocale = await delivery.withAllLocales.getEntries({
    content_type: "article", "fields.tags[all]": ["go", "web"],
  });
  assert.deepEqual(everyLocale.items.map((item) => item.sys.id), ["all"]);

  const page = await delivery.getEntries({
    content_type: "article", "fields.tags[ne]": "go", order: ["-fields.rank"], skip: 1, limit: 1,
  });
  assert.equal(page.total, 4);
  assert.deepEqual(page.items.map((item) => item.sys.id), ["changed"]);
});

test("unsupported exclusion and array filters fail explicitly", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("tags") });
  const { delivery } = createClients(baseURL);
  const article = { content_type: "article" };
  for (const query of [
    { "fields.slug[ne]": "color" },
    { "fields.tags[all]": "go" },
    { "sys.id[ne]": "" },
    { "sys.id[ne]": "all,some" },
    { "sys.id[nin]": "all,,some" },
    { "sys.id[all]": "all" },
    { "sys.revision[ne]": "one" },
    { ...article, "fields.unknown[ne]": "color" },
    { ...article, "fields.slug[nin]": "" },
    { ...article, "fields.slug[all]": "color" },
    { ...article, "fields.rank[ne]": "one" },
    { ...article, "fields.rank[nin]": "1,two" },
    { ...article, "fields.released[nin]": "2025-01-01,later" },
    { ...article, "fields.featured[ne]": "yes" },
    { ...article, "fields.tags[all]": "" },
    { ...article, "fields.tags[all]": "go," },
    { ...article, "fields.tags[nin": "go" },
    { ...article, "fields.tags[gt]": "go" },
    { ...article, order: "fields.tags" },
    { ...article, "fields.hero[ne]": "one" },
    { ...article, "fields.related": "all" },
    { ...article, "fields.related[all]": "all" },
  ]) {
    const response = await getJSON(baseURL, `${scope}/entries?${new URLSearchParams(query)}`, 400);
    assert.equal(response.sys.id, "InvalidQuery", JSON.stringify(query));
  }
  await getJSON(baseURL, `${scope}/entries?sys.id[ne]=all&sys.id[ne]=some`, 400);
  await getJSON(baseURL, `${scope}/assets?fields.title[ne]=One`, 400);
  await assert.rejects(delivery.getEntries({ ...article, "fields.slug[all]": ["color"] }),
    (error) => error.name === "InvalidQuery" && JSON.parse(error.message).status === 400);
});

test("dates without a full timestamp are compared as instants", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("dates") });
  const { delivery } = createClients(baseURL);
  const find = async (query) => (await delivery.getEntries({
    content_type: "event", order: ["fields.when"], ...query,
  })).items.map((item) => item.sys.id);

  const ordered = await delivery.getEntries({ content_type: "event", order: ["fields.when"] });
  assert.deepEqual(ordered.items.map((item) => [item.sys.id, item.fields.when]), [
    ["day", "2024-01-01"],
    ["midnight", "2024-01-01T09:00:00.000+09:00"],
    ["offset", "2024-01-02T10:00+09:00"],
    ["zoneless", "2024-01-03T10:00"],
    ["seconds", "2024-01-03T10:00:00.5"],
    ["full", "2024-01-04T10:00:00Z"],
    ["invalid", "2024-02-30"],
  ]);
  assert.deepEqual(await find({ order: ["-fields.when"] }),
    ["full", "seconds", "zoneless", "offset", "day", "midnight", "invalid"]);

  for (const value of ["2024-01-01", "2024-01-01T00:00", "2024-01-01T00:00:00", "2023-12-31T19:00-05:00"]) {
    assert.deepEqual(await find({ "fields.when": value }), ["day", "midnight"], value);
  }
  assert.deepEqual(await find({ "fields.when[in]": ["2024-01-02T01:00", "2024-01-03T10:00Z", "2024-01-04"] }),
    ["offset", "zoneless"]);
  assert.deepEqual(await find({ "fields.when[gte]": "2000-01-01T00:00:00Z" }),
    ["day", "midnight", "offset", "zoneless", "seconds", "full"]);
  assert.deepEqual(await find({ "fields.when[gt]": "2024-01-01", "fields.when[lte]": "2024-01-03T19:00+09:00" }),
    ["offset", "zoneless"]);
  assert.deepEqual(await find({ "fields.when[lt]": "2024-01-02" }), ["day", "midnight"]);
  assert.equal((await find({ "sys.updatedAt[gte]": "1970-01-01", "sys.createdAt[lt]": "1970-01-02" })).length, 7);

  for (const value of ["", "2024", "2024-13-01", "2024-02-30", "2024-01-01T", "2024-01-01Z", "10:00"]) {
    const response = await getJSON(baseURL,
      `${scope}/entries?${new URLSearchParams({ content_type: "event", "fields.when": value })}`, 400);
    assert.equal(response.sys.id, "InvalidQuery", value);
  }
});

test("select returns only the chosen properties", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  const { delivery } = createClients(baseURL);

  const ids = await delivery.getEntries({ content_type: "article", order: ["sys.id"], select: ["sys.id"] });
  assert.equal(ids.total, 4);
  assert.deepEqual(toJSON(ids.items), ["alpha", "beta", "delta", "gamma"].map((id) => ({
    sys: { id, type: "Entry" },
  })));

  const query = {
    content_type: "article",
    select: ["fields.slug", "fields.note"],
    "fields.rank": 20,
    order: ["-fields.released"],
    skip: 1,
    limit: 2,
  };
  const page = await delivery.getEntries(query);
  assert.deepEqual([page.total, page.skip, page.limit], [3, 1, 2]);
  assert.deepEqual(toJSON(page.items), [
    { sys: { id: "delta", type: "Entry" }, fields: { slug: "guide" } },
    { sys: { id: "beta", type: "Entry" }, fields: { slug: "catalog", note: null } },
  ]);
  assert.equal((await delivery.getEntries({ ...query, locale: "en-GB" })).items[1].fields.slug, "catalogue");
  assert.deepEqual((await delivery.withAllLocales.getEntries(query)).items[1].fields.slug, {
    "en-US": "catalog", "en-GB": "catalogue",
  });

  const path = `${scope}/entries?content_type=article&sys.id=beta`;
  const [whole] = (await getJSON(baseURL, path)).items;
  assert.deepEqual(whole.metadata, { tags: [], concepts: [] });
  assert.deepEqual((await getJSON(baseURL, `${path}&select=sys,fields`)).items, [
    { sys: whole.sys, fields: whole.fields },
  ]);
  assert.deepEqual((await getJSON(baseURL, `${path}&select=sys`)).items, [{ sys: whole.sys }]);
  assert.deepEqual((await getJSON(baseURL, `${path}&select=fields,fields.slug`)).items, [{ fields: whole.fields }]);
  assert.deepEqual((await getJSON(baseURL, `${path}&select=sys.contentType`)).items, [
    { sys: { contentType: whole.sys.contentType } },
  ]);
  const sparse = `${scope}/entries?content_type=article&sys.id=alpha`;
  assert.deepEqual((await getJSON(baseURL, `${sparse}&select=sys.id,fields.note`)).items, [{ sys: { id: "alpha" } }]);
  assert.deepEqual((await getJSON(baseURL, `${sparse}&select=sys.locale&locale=*`)).items, [{}]);
  assert.deepEqual(
    await getJSON(baseURL, `${scope}/entries/beta?select=sys.id`),
    await getJSON(baseURL, `${scope}/entries/beta`),
  );

  const sdkPage = await delivery.getEntries({ "sys.id": "beta", select: ["metadata"] });
  assert.deepEqual(toJSON(sdkPage.items), [{ sys: { id: "beta", type: "Entry" }, metadata: whole.metadata }]);
  const untyped = `${scope}/entries?sys.id=beta`;
  for (const [select, metadata] of [
    ["metadata", { tags: [], concepts: [] }],
    ["metadata.tags", { tags: [] }],
    ["metadata.concepts", { concepts: [] }],
    ["metadata.tags,metadata.concepts", { tags: [], concepts: [] }],
    ["metadata,metadata.tags", { tags: [], concepts: [] }],
  ]) {
    const result = await getJSON(baseURL, `${untyped}&select=${select}`);
    assert.deepEqual(result.items, [{ metadata }], select);
    assert.equal(result.includes, undefined);
  }
});

test("select includes only the links of the chosen fields", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("linked") });
  const { delivery } = createClients(baseURL);
  const query = { content_type: "article", "sys.id": "root" };

  const full = await delivery.getEntries(query);
  for (const item of [...full.items, ...full.includes.Entry, ...full.includes.Asset]) {
    assert.deepEqual(item.metadata, { tags: [], concepts: [] });
  }
  const hero = await delivery.getEntries({ ...query, select: ["fields.hero"] });
  assert.deepEqual(Object.keys(hero.items[0].fields), ["hero"]);
  assert.equal(hero.items[0].fields.hero.sys.type, "Asset");
  assert.equal(hero.items[0].metadata, undefined);
  assert.deepEqual(hero.includes.Asset.map((item) => item.sys.id), ["root"]);
  assert.deepEqual(hero.includes.Asset[0].metadata, { tags: [], concepts: [] });
  assert.equal(Object.hasOwn(hero.includes, "Entry"), false);
  assert.equal(hero.errors, undefined);

  const related = await delivery.getEntries({ ...query, select: ["fields.related"] });
  assert.deepEqual(Object.keys(related.items[0].fields), ["related"]);
  assert.deepEqual(related.includes.Asset.map((item) => item.sys.id), ["root"]);
  assert.deepEqual(related.includes.Entry.map((item) => item.sys.id), ["child"]);
  assert.deepEqual(related.includes.Entry[0].metadata, { tags: [], concepts: [] });
  assert.equal(related.includes.Entry[0].fields.hero.sys.id, "root");
  assert.deepEqual(related.errors.map((item) => item.details.id), ["missing", "draft"]);

  const ids = await getJSON(baseURL, `${scope}/entries?content_type=article&select=sys.id`);
  assert.equal(Object.hasOwn(ids, "includes"), false);
  assert.equal(Object.hasOwn(ids, "errors"), false);
});

test("select applies to asset collections without a content type", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { delivery } = createClients(baseURL);
  const assets = await delivery.getAssets({ select: ["fields.title"] });
  assert.deepEqual(toJSON(assets.items), [
    { sys: { id: "intro", type: "Asset" }, fields: { title: "Sample image" } },
  ]);
  const concepts = await delivery.getAssets({ select: ["metadata.concepts"] });
  assert.deepEqual(toJSON(concepts.items), [
    { sys: { id: "intro", type: "Asset" }, metadata: { concepts: [] } },
  ]);
  await getJSON(baseURL, `${scope}/assets?select=sys.contentType`, 400);
  await getJSON(baseURL, `${scope}/assets?select=fields.slug`, 400);
});

test("invalid selections fail explicitly", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("search") });
  for (const [query, reason] of [
    ["select=fields.slug", /content_type/],
    ["content_type=article&select=", /list of properties/],
    ["content_type=article&select=sys.id,", /""/],
    ["content_type=article&select=fields.unknown", /"fields\.unknown"/],
    ["content_type=article&select=fields.slug.en-US", /"fields\.slug\.en-US"/],
    ["content_type=article&select=sys.unknown", /"sys\.unknown"/],
    ["content_type=article&select=metadata.unknown", /"metadata\.unknown"/],
    ["select=metadata.tags.sys", /"metadata\.tags\.sys"/],
    [`content_type=article&select=${Array(101).fill("sys.id")}`, /at most 100/],
  ]) {
    const response = await getJSON(baseURL, `${scope}/entries?${query}`, 400);
    assert.equal(response.sys.id, "InvalidQuery");
    assert.match(response.details.reason, reason);
  }
  await getJSON(baseURL, `${scope}/entries?content_type=article&select=${Array(100).fill("sys.id")}`);
});
