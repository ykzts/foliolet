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

  assertContractEqual(entry, await delivery.getEntry("intro"), toJSON);
  assertContractEqual(asset, await delivery.getAsset("intro"), toJSON);
  assertContractEqual(entries, await delivery.getEntries(), toJSON);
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
