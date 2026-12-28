import assert from "node:assert/strict";
import { copyFile, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const fixture = (name) => fileURLToPath(new URL(`../../testdata/seeds/${name}/`, import.meta.url));
const toJSON = (value) => JSON.parse(JSON.stringify(value));
const localized = (value) => ({ "en-US": value });
const names = (items) => items.map((item) => `${item.sys.type}:${item.sys.id}`);

// Seeds published entries e0 to e<n - 1> of alternating content types, a draft,
// and an asset.
async function workspace(t, entries = 5) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-sync-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const fields = [{ id: "title", type: "Symbol", localized: true }, { id: "slug", type: "Symbol" }];
  await writeFile(join(directory, "seed.json"), JSON.stringify({
    version: 1,
    space: "fixtures",
    environment: "main",
    locales: [{ code: "en-US", default: true }, { code: "de", fallback: "en-US" }],
    contentTypes: [{ id: "article", fields }, { id: "page", fields }],
    entries: [
      ...Array.from({ length: entries }, (_, index) => ({
        id: `e${index}`,
        contentType: index % 2 ? "page" : "article",
        status: "published",
        fields: {
          title: { "en-US": `Title ${index}`, de: `Titel ${index}` },
          slug: { "en-US": `slug-${index}`, de: "ignored" },
        },
      })),
      { id: "draft", contentType: "article", fields: { title: localized("Draft") } },
    ],
    assets: [{
      id: "image",
      status: "published",
      fields: {
        title: localized("Image"),
        file: localized({ url: "//images.example/image.png", fileName: "image.png", contentType: "image/png" }),
      },
    }],
  }));
  return { seedDirectory: directory, databaseFile: join(directory, "state.db") };
}

async function getJSON(baseURL, path, status = 200) {
  const response = await request(baseURL, path);
  assert.equal(response.status, status, path);
  return response.json();
}

// Follows the links of the raw responses and returns every page.
async function traverse(baseURL, path) {
  const pages = [];
  for (let next = path; next;) {
    const page = await getJSON(baseURL, next);
    assert.deepEqual(page.sys, { type: "Array" });
    assert.notEqual("nextPageUrl" in page, "nextSyncUrl" in page, "a page has exactly one link");
    pages.push(page);
    next = page.nextPageUrl;
  }
  return pages;
}

const itemsOf = (pages) => pages.flatMap((page) => page.items);
const syncURL = (pages) => pages.at(-1).nextSyncUrl;

function editor(management) {
  const entry = (id) => ({ entryId: id });
  return {
    async publish(id, title) {
      const current = await management.entry.get(entry(id));
      const draft = await management.entry.update(entry(id), {
        ...current, fields: { ...current.fields, title: localized(title) },
      });
      return management.entry.publish(entry(id), draft);
    },
    async edit(id, title) {
      const current = await management.entry.get(entry(id));
      return management.entry.update(entry(id), { ...current, fields: { title: localized(title) } });
    },
    unpublish: (id) => management.entry.unpublish(entry(id)),
    remove: (id) => management.entry.delete(entry(id)),
    create: (id, title) => management.entry.createWithId(
      { ...entry(id), contentTypeId: "article" }, { fields: { title: localized(title) } },
    ),
  };
}

// Applies a sync result as an application with a local cache would.
function apply(cache, result) {
  for (const item of [...result.entries, ...result.assets]) {
    cache.set(`${item.sys.type}:${item.sys.id}`, toJSON(item));
  }
  for (const item of [...result.deletedEntries, ...result.deletedAssets]) {
    cache.delete(`${item.sys.type.replace("Deleted", "")}:${item.sys.id}`);
  }
}

async function published(client) {
  const [entries, assets] = await Promise.all([
    client.withAllLocales.getEntries({ include: 0 }), client.withAllLocales.getAssets(),
  ]);
  return new Map([...entries.items, ...assets.items].map((item) => [`${item.sys.type}:${item.sys.id}`, toJSON(item)]));
}

const reset = (baseURL) => request(baseURL, "/__foliolet/reset", {
  method: "POST", headers: { "X-Foliolet-Control": "reset" },
});

test("the SDK rebuilds a cache over multiple pages and applies deltas", async (t) => {
  const { baseURL } = await startFoliolet(t, await workspace(t));
  const { delivery, management } = createClients(baseURL);
  const { publish, edit, unpublish, remove, create } = editor(management);
  const client = delivery.withoutLinkResolution;
  const cache = new Map();

  const initial = await client.sync({ initial: true, limit: 2 });
  assert.equal(initial.entries.length, 5);
  assert.equal(initial.assets.length, 1);
  assert.deepEqual(initial.deletedEntries, []);
  for (const item of [...initial.entries, ...initial.assets]) {
    assert.deepEqual(item.metadata, { tags: [], concepts: [] });
  }
  const first = initial.entries.find((item) => item.sys.id === "e0");
  assert.deepEqual(first.fields, {
    title: { "en-US": "Title 0", de: "Titel 0" }, slug: { "en-US": "slug-0" },
  });
  assert.equal(first.sys.locale, undefined);
  apply(cache, initial);
  assert.deepEqual(cache, await published(client));

  // Neither an empty delta nor draft changes return items.
  let delta = await client.sync({ nextSyncToken: initial.nextSyncToken });
  await edit("e4", "Draft edit");
  await create("temporary", "Never published");
  await remove("temporary");
  delta = await client.sync({ nextSyncToken: delta.nextSyncToken });
  for (const items of [delta.entries, delta.assets, delta.deletedEntries, delta.deletedAssets]) {
    assert.deepEqual(items, []);
  }

  await publish("e0", "Republished");
  await publish("e0", "Republished twice");
  await publish("draft", "First publication");
  await unpublish("e1");
  await unpublish("e2");
  await remove("e2");
  await unpublish("e3");
  await publish("e3", "Published again");
  const image = await management.asset.get({ assetId: "image" });
  await management.asset.unpublish({ assetId: image.sys.id });
  delta = await client.sync({ nextSyncToken: delta.nextSyncToken });
  assert.deepEqual(names(delta.entries), ["Entry:e0", "Entry:draft", "Entry:e3"]);
  assert.deepEqual(names(delta.deletedEntries), ["DeletedEntry:e1", "DeletedEntry:e2"]);
  assert.deepEqual(names(delta.deletedAssets), ["DeletedAsset:image"]);
  for (const item of [...delta.deletedEntries, ...delta.deletedAssets]) {
    assert.deepEqual(Object.keys(item), ["sys"]);
  }
  assert.deepEqual(delta.entries[0].fields.title, localized("Republished twice"));
  apply(cache, delta);
  assert.deepEqual(cache, await published(client));

  // Removing a resource that is already unpublished changes nothing.
  await remove("e1");
  const empty = await client.sync({ nextSyncToken: delta.nextSyncToken });
  assert.deepEqual(empty.deletedEntries, []);

  // An ID can be used again.
  await create("e2", "Recreated");
  await publish("e2", "Recreated");
  apply(cache, await client.sync({ nextSyncToken: empty.nextSyncToken }));
  assert.deepEqual(cache, await published(client));
});

test("deleted resources only have system fields", async (t) => {
  const { baseURL } = await startFoliolet(t, await workspace(t));
  const { unpublish } = editor(createClients(baseURL).management);
  const before = await getJSON(baseURL, `${scope}/entries/e1`);
  const initial = await getJSON(baseURL, `${scope}/sync?initial=true`);
  const { sys } = await unpublish("e1");
  const { items } = await getJSON(baseURL, initial.nextSyncUrl);
  assert.deepEqual(items, [{
    sys: {
      id: "e1", type: "DeletedEntry", space: before.sys.space, environment: before.sys.environment,
      revision: 1, createdAt: before.sys.createdAt, updatedAt: sys.updatedAt, deletedAt: sys.updatedAt,
    },
  }]);
});

test("sync links keep the route, the page size, and the filters", async (t) => {
  const { baseURL } = await startFoliolet(t, await workspace(t));
  const { publish, unpublish } = editor(createClients(baseURL).management);

  for (const route of [`${scope}/sync`, "/spaces/fixtures/sync"]) {
    const pages = await traverse(baseURL, `${route}?initial=true&limit=4&access_token=dummy`);
    assert.deepEqual(pages.map((page) => page.items.length), [4, 2]);
    for (const link of [pages[0].nextPageUrl, pages[1].nextSyncUrl]) {
      const { origin, pathname, searchParams } = new URL(link);
      assert.equal(origin, baseURL.origin);
      assert.equal(pathname, route);
      assert.deepEqual([...searchParams.keys()], ["sync_token"]);
    }
  }

  const filters = [
    ["", ["Asset:image", "Entry:e0", "Entry:e1", "Entry:e2", "Entry:e3", "Entry:e4"],
      ["Entry:e0", "Entry:e1", "DeletedEntry:e2", "DeletedEntry:e3", "DeletedAsset:image"]],
    ["&type=Entry", ["Entry:e0", "Entry:e1", "Entry:e2", "Entry:e3", "Entry:e4"], ["Entry:e0", "Entry:e1"]],
    ["&type=Entry&content_type=article", ["Entry:e0", "Entry:e2", "Entry:e4"], ["Entry:e0"]],
    ["&type=Asset", ["Asset:image"], []],
    ["&type=Deletion", [], ["DeletedEntry:e2", "DeletedEntry:e3", "DeletedAsset:image"]],
    ["&type=DeletedEntry", [], ["DeletedEntry:e2", "DeletedEntry:e3"]],
    ["&type=DeletedAsset", [], ["DeletedAsset:image"]],
  ];
  filters.push(["&type=all", ...filters[0].slice(1)]);
  const links = [];
  for (const [filter, initial] of filters) {
    const pages = await traverse(baseURL, `${scope}/sync?initial=true&limit=1${filter}`);
    assert.deepEqual(names(itemsOf(pages)), initial, filter);
    links.push(syncURL(pages));
  }
  await publish("e0", "Changed");
  await publish("e1", "Changed");
  await unpublish("e2");
  await unpublish("e3");
  await createClients(baseURL).management.asset.unpublish({ assetId: "image" });
  for (const [index, [filter, , delta]] of filters.entries()) {
    const pages = await traverse(baseURL, links[index]);
    assert.deepEqual(names(itemsOf(pages)), delta, filter);
    assert.equal(pages.length, Math.max(1, delta.length), filter);
  }

  // Only a type filter for deletions includes earlier ones.
  assert.deepEqual(names(itemsOf(await traverse(baseURL, `${scope}/sync?initial=true`))),
    ["Entry:e4", "Entry:e0", "Entry:e1"]);
  assert.deepEqual(names(itemsOf(await traverse(baseURL, `${scope}/sync?initial=true&type=Deletion`))),
    ["DeletedEntry:e2", "DeletedEntry:e3", "DeletedAsset:image"]);
});

test("changes between pages arrive with the next synchronization", async (t) => {
  const { baseURL } = await startFoliolet(t, await workspace(t));
  const { delivery, management } = createClients(baseURL);
  const { publish, unpublish } = editor(management);
  const client = delivery.withoutLinkResolution;
  const cache = new Map();

  let page = await client.sync({ initial: true, limit: 3 }, { paginate: false });
  assert.deepEqual(names([...page.assets, ...page.entries]), ["Asset:image", "Entry:e0", "Entry:e1"]);
  apply(cache, page);
  await publish("e0", "Changed after its page");
  await unpublish("e1");
  await publish("e2", "Changed before its page");
  await unpublish("e3");
  await publish("draft", "New");

  page = await client.sync({ nextPageToken: page.nextPageToken }, { paginate: false });
  assert.deepEqual(names([...page.entries, ...page.deletedEntries]), ["Entry:e4"]);
  assert.equal(page.nextPageToken, undefined);
  apply(cache, page);

  const delta = await client.sync({ nextSyncToken: page.nextSyncToken });
  assert.deepEqual(names(delta.entries), ["Entry:e0", "Entry:e2", "Entry:draft"]);
  assert.deepEqual(names(delta.deletedEntries), ["DeletedEntry:e1", "DeletedEntry:e3"]);
  apply(cache, delta);
  assert.deepEqual(cache, await published(client));
});

test("clients recover from tokens that a reset or restart invalidates", async (t) => {
  const { seedDirectory } = await workspace(t);
  let server = await startFoliolet(t, { seedDirectory });
  let cache;
  let token;

  // Synchronizes from the token, or from the start if the server rejects it.
  async function synchronize(baseURL) {
    const client = createClients(baseURL).delivery.withoutLinkResolution;
    let result;
    let recovered = false;
    try {
      result = await client.sync(token ? { nextSyncToken: token } : { initial: true });
    } catch (error) {
      // Unlike its other methods, sync does not wrap the HTTP error.
      assert.equal(error.response?.status, 400);
      assert.equal(error.response.data.sys.id, "InvalidQuery");
      assert.match(error.response.data.details.reason, /initial=true/);
      recovered = true;
      result = await client.sync({ initial: true });
    }
    if (!token || recovered) {
      cache = new Map();
    }
    apply(cache, result);
    token = result.nextSyncToken;
    assert.deepEqual(cache, await published(client));
    return recovered;
  }

  assert.equal(await synchronize(server.baseURL), false);
  await editor(createClients(server.baseURL).management).publish("draft", "Lost on reset");
  assert.equal(await synchronize(server.baseURL), false);
  assert.ok(cache.has("Entry:draft"));

  const { nextPageUrl } = await getJSON(server.baseURL, `${scope}/sync?initial=true&limit=1`);
  assert.equal((await reset(server.baseURL)).status, 204);
  await getJSON(server.baseURL, nextPageUrl, 400);
  assert.equal(await synchronize(server.baseURL), true);
  assert.ok(!cache.has("Entry:draft"));
  assert.equal(await synchronize(server.baseURL), false);

  await server.stop();
  server = await startFoliolet(t, { seedDirectory });
  assert.equal(await synchronize(server.baseURL), true);
});

test("tokens of a database file stay valid until it is reset", async (t) => {
  const options = await workspace(t);
  let server = await startFoliolet(t, options);
  const initial = await getJSON(server.baseURL, `${scope}/sync?initial=true&limit=4`);
  const { nextSyncUrl } = await getJSON(server.baseURL, initial.nextPageUrl);
  await editor(createClients(server.baseURL).management).unpublish("e0");
  await server.stop();

  const local = (link) => link.slice(new URL(link).origin.length);
  server = await startFoliolet(t, options);
  assert.equal((await getJSON(server.baseURL, local(initial.nextPageUrl))).items.length, 2);
  await editor(createClients(server.baseURL).management).publish("e1", "After the restart");
  const delta = await getJSON(server.baseURL, local(nextSyncUrl));
  assert.deepEqual(names(delta.items), ["DeletedEntry:e0", "Entry:e1"]);
  await server.stop();

  // An older copy of the file does not contain the changes of a newer token.
  const copy = `${options.databaseFile}.copy`;
  await copyFile(options.databaseFile, copy);
  server = await startFoliolet(t, options);
  await editor(createClients(server.baseURL).management).unpublish("e1");
  const newer = await getJSON(server.baseURL, local(delta.nextSyncUrl));
  await server.stop();
  server = await startFoliolet(t, { ...options, databaseFile: copy });
  await getJSON(server.baseURL, local(newer.nextSyncUrl), 400);
  await getJSON(server.baseURL, local(delta.nextSyncUrl));
  await server.stop();

  server = await startFoliolet(t, { ...options, resetDatabase: true });
  await getJSON(server.baseURL, local(nextSyncUrl), 400);
});

test("invalid sync requests are rejected", async (t) => {
  const { baseURL } = await startFoliolet(t, await workspace(t));
  const { nextSyncUrl } = await getJSON(baseURL, `${scope}/sync?initial=true`);
  const token = new URL(nextSyncUrl).searchParams.get("sync_token");
  const altered = `${token.slice(0, -4)}${token.at(-4) === "A" ? "B" : "A"}${token.slice(-3)}`;

  for (const [query, reason] of [
    ["", /initial=true or a sync_token/],
    ["initial=false", /initial=true/],
    ["initial=true&initial=true", /one value/],
    ["initial=true&limit=0", /from 1 to 1000/],
    ["initial=true&limit=1001", /from 1 to 1000/],
    ["initial=true&type=ContentType", /unsupported type/],
    ["initial=true&content_type=article", /requires type=Entry/],
    ["initial=true&type=Asset&content_type=article", /requires type=Entry/],
    ["initial=true&type=Entry&content_type=unknown", /unknown content type/],
    ["initial=true&locale=de", /unsupported query option "locale"/],
    [`initial=true&sync_token=${token}`, /cannot be combined/],
    [`sync_token=${token}&limit=5`, /cannot be combined/],
    ["sync_token=", /sync_token is invalid/],
    ["sync_token=unknown", /sync_token is invalid/],
    [`sync_token=${token.slice(0, -1)}`, /sync_token is invalid/],
    [`sync_token=${altered}`, /sync_token is invalid/],
  ]) {
    const error = await getJSON(baseURL, `${scope}/sync?${query}`, 400);
    assert.deepEqual(error.sys, { type: "Error", id: "InvalidQuery" }, query);
    assert.match(error.details.reason, reason, query);
  }
  for (const path of ["/spaces/unknown/sync", "/spaces/fixtures/environments/unknown/sync"]) {
    for (const query of ["initial=true", `sync_token=${token}`]) {
      assert.equal((await getJSON(baseURL, `${path}?${query}`, 404)).sys.id, "NotFound");
    }
  }
});

test("an empty catalog returns a token for later publications", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("empty") });
  const { delivery, management } = createClients(baseURL);
  const { nextSyncToken, entries, assets } = await delivery.sync({ initial: true });
  assert.deepEqual([entries, assets], [[], []]);
  await management.asset.createWithId({ assetId: "image" }, {
    fields: { file: localized({ url: "//images.example/a.png", fileName: "a.png", contentType: "image/png" }) },
  });
  await management.asset.publish({ assetId: "image" }, { sys: { version: 1 } });
  assert.deepEqual(names((await delivery.sync({ nextSyncToken })).assets), ["Asset:image"]);
});

test("synchronized assets have the URLs of their local files", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("local-files") });
  const { delivery } = createClients(baseURL);
  const { assets } = await delivery.sync({ initial: true });
  const card = assets.find((asset) => asset.sys.id === "card");
  for (const { url } of Object.values(card.fields.file)) {
    assert.equal((await request(baseURL, url)).status, 200);
  }
});
