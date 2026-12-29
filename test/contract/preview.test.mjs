import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const fixture = (name) => fileURLToPath(new URL(`../../testdata/seeds/${name}/`, import.meta.url));
const ids = (collection) => collection.items.map((item) => item.sys.id);
const notFound = { message: "The resource could not be found." };
const model = { contentTypeId: "article" };

async function start(t, seed, options = {}) {
  const server = await startFoliolet(t, { seedDirectory: fixture(seed), preview: true, ...options });
  const { delivery, management } = createClients(server.baseURL);
  const { delivery: preview } = createClients(server.previewURL);
  return { ...server, delivery, management, preview };
}

async function reset(baseURL) {
  const response = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(response.status, 204);
}

test("Preview includes draft assets linked from the last included entry", async (t) => {
  const { preview } = await start(t, "linked");
  const page = await preview.withoutLinkResolution.getEntries({ "sys.id": "root", include: 2 });
  assert.deepEqual(page.includes.Entry.map(({ sys }) => sys.id), ["child", "draft", "grandchild"]);
  assert.deepEqual(page.includes.Asset.map(({ sys }) => sys.id), ["root", "draft-image", "other-image"]);
  assert.deepEqual(page.errors.map(({ details }) => [details.linkType, details.id]), [
    ["Entry", "missing"], ["Asset", "missing-image"],
  ]);
});

test("Preview follows drafts while Delivery follows publications", { timeout: 10000 }, async (t) => {
  const topics = [];
  const receiver = createServer((incoming, response) => {
    topics.push(incoming.headers["x-contentful-topic"]);
    incoming.resume();
    response.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const actions = ["create", "save", "publish", "unpublish", "delete"];
  const { baseURL, delivery, management, preview } = await start(t, "populated", {
    webhooks: [{
      name: "changes", url: `http://127.0.0.1:${receiver.address().port}`,
      topics: ["Entry", "Asset"].flatMap((kind) => actions.map((action) => `ContentManagement.${kind}.${action}`)),
    }],
  });
  const params = { entryId: "missing" };

  // Reads the entry by ID, in a collection, and through the link of another entry.
  async function read(client, title) {
    const page = await client.getEntries({ "sys.id": "missing" });
    const { related } = (await client.withoutUnresolvableLinks.getEntry("intro")).fields;
    const linked = related.filter((entry) => entry.sys.id === "missing");
    if (title === undefined) {
      await assert.rejects(client.getEntry("missing"), notFound);
      assert.deepEqual([page.total, page.items, linked], [0, [], []]);
      return undefined;
    }
    const entry = await client.getEntry("missing");
    assert.equal(entry.fields.title, title);
    assert.deepEqual(entry.metadata, { tags: [], concepts: [] });
    assert.deepEqual([page.total, page.items, linked], [1, [entry], [entry]]);
    return entry.sys;
  }

  assert.deepEqual(ids(await delivery.getEntries()), ["intro"]);
  assert.deepEqual(ids(await preview.getEntries()), ["draft", "intro"]);
  assert.equal(await read(preview, undefined), undefined);

  const fields = { title: { "en-US": "First", "en-GB": "First", "fr-CA": "First" } };
  const created = await management.entry.createWithId({ ...params, ...model }, { fields });
  await read(delivery, undefined);
  let sys = await read(preview, "First");
  assert.equal(sys.revision, 0);
  assert.ok(!("publishedVersion" in sys));
  assert.deepEqual([sys.createdAt, sys.updatedAt], [created.sys.createdAt, created.sys.updatedAt]);

  const published = await management.entry.publish(params, created);
  const publication = await read(delivery, "First");
  sys = await read(preview, "First");
  assert.deepEqual([sys.revision, sys.publishedVersion], [1, published.sys.publishedVersion]);

  published.fields.title["en-US"] = "Second";
  const edited = await management.entry.update(params, published);
  assert.deepEqual(await read(delivery, "First"), publication);
  sys = await read(preview, "Second");
  assert.deepEqual([sys.revision, sys.publishedVersion], [1, published.sys.publishedVersion]);
  assert.equal(sys.updatedAt, edited.sys.updatedAt);

  const republished = await management.entry.publish(params, edited);
  assert.equal((await read(delivery, "Second")).revision, 2);
  assert.equal((await read(preview, "Second")).revision, 2);

  await management.entry.unpublish(params, republished);
  await read(delivery, undefined);
  assert.ok(!("publishedVersion" in await read(preview, "Second")));

  await management.entry.delete(params);
  await read(delivery, undefined);
  await read(preview, undefined);

  const heroTitle = async (client) => (await client.getEntry("intro")).fields.hero.fields.title;
  const asset = await management.asset.get({ assetId: "intro" });
  asset.fields.title["en-US"] = "Edited image";
  const editedAsset = await management.asset.update({ assetId: "intro" }, asset);
  assert.equal((await delivery.getAsset("intro")).fields.title, "Sample image");
  assert.equal(await heroTitle(delivery), "Sample image");
  const previewAsset = await preview.getAsset("intro");
  assert.equal(previewAsset.fields.title, "Edited image");
  assert.deepEqual(previewAsset.metadata, { tags: [], concepts: [] });
  assert.equal(await heroTitle(preview), "Edited image");
  await management.asset.publish({ assetId: "intro" }, editedAsset);
  assert.equal(await heroTitle(delivery), "Edited image");

  // Only the Management writes sent events and changed versions.
  const expected = [
    "Entry.create", "Entry.publish", "Entry.save", "Entry.publish", "Entry.unpublish", "Entry.delete",
    "Asset.save", "Asset.publish",
  ].map((topic) => `ContentManagement.${topic}`);
  while (topics.length < expected.length) await new Promise((resolve) => setTimeout(resolve, 10));
  assert.deepEqual(topics, expected);
  assert.equal((await management.entry.get({ entryId: "draft" })).sys.version, 1);

  await reset(baseURL);
  assert.equal(await heroTitle(delivery), "Sample image");
  assert.equal(await heroTitle(preview), "Sample image");
  assert.deepEqual(ids(await preview.getEntries()), ["draft", "intro"]);
  assert.deepEqual(topics, expected);
});

test("Preview resolves locales, filters, order and pages against drafts", async (t) => {
  const { delivery, management, preview } = await start(t, "unpublished-edits");

  assert.equal((await delivery.getEntry("intro", { locale: "en-GB" })).fields.title, "Original title");
  assert.equal((await preview.getEntry("intro", { locale: "en-GB" })).fields.title, "Unpublished translation");
  assert.deepEqual((await preview.withAllLocales.getEntry("intro")).fields.title, {
    "en-US": "Edited title", "en-GB": "Unpublished translation",
  });

  for (const id of ["a", "b"]) {
    await management.entry.createWithId({ entryId: id, ...model }, { fields: { title: { "en-US": `Draft ${id}` } } });
  }
  assert.equal((await preview.getEntry("a", { locale: "en-GB" })).fields.title, "Draft a");
  const find = async (client, query) => {
    const page = await client.getEntries({ content_type: "article", ...query });
    return [page.total, ...ids(page)];
  };
  for (const [query, published, drafts] of [
    [{ "fields.title": "Original title" }, [1, "intro"], [0]],
    [{ "fields.title": "Edited title" }, [0], [1, "intro"]],
    [{ "fields.title[in]": "Draft a,Edited title", order: "sys.id" }, [0], [2, "a", "intro"]],
    [{ "fields.title[ne]": "Draft a", order: "sys.id" }, [1, "intro"], [2, "b", "intro"]],
    [{ "sys.revision": 0, order: "-sys.id" }, [0], [2, "b", "a"]],
    [{ order: "-fields.title", limit: 1, skip: 1 }, [1], [3, "b"]],
  ]) {
    assert.deepEqual(await find(delivery, query), published, JSON.stringify(query));
    assert.deepEqual(await find(preview, query), drafts, JSON.stringify(query));
  }

  // A draft edit moves the entry to the front of the default order.
  const intro = await management.entry.get({ entryId: "intro" });
  await management.entry.update({ entryId: "intro" }, intro);
  assert.equal(ids(await preview.getEntries())[0], "intro");
});

test("Preview reference filters use the drafts of linked entries", async (t) => {
  const { delivery, management, preview } = await start(t, "reference-search");
  const find = async (client, filters) => ids(await client.getEntries({
    content_type: "article", order: "sys.id", "fields.author.sys.contentType.sys.id": "author", ...filters,
  }));
  const check = async (cases) => {
    for (const [filters, published, drafts] of cases) {
      assert.deepEqual(await find(delivery, filters), published, JSON.stringify(filters));
      assert.deepEqual(await find(preview, filters), drafts, JSON.stringify(filters));
    }
  };

  // The entry "ada" has unpublished edits, and "unpublished" is only a draft.
  await check([
    [{ "fields.author.fields.slug": "ada" }, ["ada-first", "ada-second"], ["draft-link"]],
    [{ "fields.author.fields.slug": "ada-draft" }, [], ["ada-first", "ada-second"]],
    [{ "fields.author.fields.slug": "ada-uk", locale: "en-GB" }, ["ada-first", "bea-story"], []],
    [{ "fields.author.fields.slug": "ada-draft", locale: "en-GB" }, [], ["ada-first", "bea-story"]],
    [{ "fields.author.fields.rank[exists]": false }, [], ["ada-first", "ada-second", "draft-link"]],
    [{ "fields.author.fields.slug": "zed" }, [], []],
  ]);

  await management.entry.createWithId(
    { entryId: "missing", contentTypeId: "author" }, { fields: { slug: { "en-US": "zed" } } },
  );
  await check([
    [{ "fields.author.fields.slug": "zed" }, [], ["missing-link"]],
    [{ "fields.author.fields.slug[ne]": "ada" }, ["bea-story"], ["ada-first", "ada-second", "bea-story", "missing-link"]],
  ]);
});

test("Preview full-text search uses drafts and their locale fallback", async (t) => {
  const { delivery, preview } = await start(t, "text-search");
  const find = async (client, text, locale) => ids(await client.getEntries({
    content_type: "article", "fields.title[match]": text, locale, order: "sys.id",
  }));
  for (const [text, locale, published, drafts] of [
    ["content", "en-US", ["cat"], ["cat", "edited", "new"]],
    ["released", "en-US", ["edited"], []],
    ["draft", "ja", [], ["edited"]],
    ["新しい", "ja", [], ["new"]],
  ]) {
    assert.deepEqual(await find(delivery, text, locale), published, text);
    assert.deepEqual(await find(preview, text, locale), drafts, text);
  }
});

test("global query searches the Preview draft through locale fallback", async (t) => {
  const { baseURL, previewURL, delivery, preview } = await start(t, "text-search");
  for (const [query, published, drafts] of [
    ["draft content", [], ["edited"]],
    ["released notes", ["edited"], []],
    ["新しい", [], ["new"]],
  ]) {
    const params = { query, locale: "ja", order: "sys.id" };
    for (const [url, client, expected] of [[baseURL, delivery, published], [previewURL, preview, drafts]]) {
      const response = await request(url, `${scope}/entries?${new URLSearchParams(params)}`);
      assert.equal(response.status, 200);
      const raw = await response.json();
      const sdk = await client.getEntries(params);
      assert.deepEqual([raw.total, ids(raw)], [expected.length, expected], query);
      assert.deepEqual([sdk.total, ids(sdk)], [expected.length, expected], query);
    }
  }
});

test("drafts stay on the preview address and away from other sites", async (t) => {
  const { baseURL, previewURL } = await start(t, "populated");
  const draft = `${scope}/entries/draft`;
  const get = (base, path, headers) => request(base, path, { headers });

  // The Host header and the token do not turn Delivery into Preview.
  for (const headers of [{ host: previewURL.host }, { authorization: "Bearer preview" }, { origin: "http://localhost:3000" }]) {
    const response = await get(baseURL, draft, headers);
    assert.equal(response.status, 404);
    assert.ok(!(await response.text()).includes("Draft only"));
  }

  const local = await get(previewURL, draft, { origin: "http://localhost:3000" });
  assert.equal(local.status, 200);
  assert.equal(local.headers.get("access-control-allow-origin"), "http://localhost:3000");
  assert.equal(local.headers.get("vary"), "Origin");
  const foreign = await get(previewURL, draft, { origin: "https://attacker.example" });
  assert.equal(foreign.status, 403);
  assert.equal(foreign.headers.get("access-control-allow-origin"), null);
  assert.equal((await foreign.json()).sys.id, "AccessDenied");

  // The preview address has no other API.
  const management = "application/vnd.contentful.management.v1+json";
  for (const [path, method, status] of [
    [draft, "PUT", 405],
    [draft, "DELETE", 405],
    [`${draft}/published`, "PUT", 404],
    ["/__foliolet/reset", "POST", 404],
    ["/spaces/fixtures/webhook_definitions", "GET", 404],
    [`${scope}/sync?initial=true`, "GET", 404],
  ]) {
    const response = await request(previewURL, path, {
      method, headers: { accept: management, "X-Foliolet-Control": "reset" },
    });
    assert.equal(response.status, status, `${method} ${path}`);
  }
});

test("Preview returns local files with its own address", async (t) => {
  const { delivery, management, preview, previewURL } = await start(t, "local-files");
  await management.asset.unpublish({ assetId: "card" });
  await assert.rejects(delivery.getAsset("card"), { name: "NotFound" });
  const { url } = (await preview.getEntry("cards")).fields.image.fields.file;
  assert.equal(new URL(url).origin, previewURL.origin);
  const response = await request(previewURL, new URL(url).pathname);
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("content-type"), "image/png");
});

test("Preview is off unless it has an address", async (t) => {
  const { previewURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  assert.equal(previewURL, undefined);
});
