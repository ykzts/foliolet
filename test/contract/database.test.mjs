import assert from "node:assert/strict";
import { once } from "node:events";
import { cp, mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const fixture = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const path = "/spaces/fixtures/environments/main/entries/intro";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const seededTitle = "A tiny catalog";

async function workspace(t) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-database-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const seedDirectory = join(directory, "seed");
  await cp(fixture, seedDirectory, { recursive: true });
  return { seedDirectory, databaseFile: join(directory, "state.db") };
}

async function readFiles(directory) {
  const files = await readdir(directory, { recursive: true, withFileTypes: true });
  return Object.fromEntries(await Promise.all(files.filter((file) => file.isFile()).map(async (file) => {
    const name = join(file.parentPath, file.name);
    return [name, await readFile(name, "utf8")];
  })));
}

async function readDraft(baseURL) {
  const response = await request(baseURL, path, { headers: cma });
  assert.equal(response.status, 200);
  return response.json();
}

async function readPublished(baseURL) {
  const response = await request(baseURL, path);
  assert.equal(response.status, 200);
  return (await response.json()).fields.title;
}

async function save(baseURL, title) {
  const { fields, sys } = await readDraft(baseURL);
  const response = await request(baseURL, path, {
    method: "PUT",
    headers: { ...cma, "X-Contentful-Version": String(sys.version) },
    body: JSON.stringify({ fields: { ...fields, title: { "en-US": title, "en-GB": title, "fr-CA": title } } }),
  });
  assert.equal(response.status, 200);
}

async function publish(baseURL) {
  const { sys } = await readDraft(baseURL);
  const response = await request(baseURL, `${path}/published`, {
    method: "PUT", headers: { ...cma, "X-Contentful-Version": String(sys.version) },
  });
  assert.equal(response.status, 200);
  return response.headers.get("x-foliolet-event");
}

const inspect = (baseURL, event, query = "") => request(baseURL, `/__foliolet/deliveries/${event}${query}`);

test("a database file keeps edits and publications until an explicit reset", async (t) => {
  const { seedDirectory, databaseFile } = await workspace(t);
  const seedFiles = await readFiles(seedDirectory);
  const options = { seedDirectory, databaseFile };

  let server = await startFoliolet(t, options);
  assert.equal(await readPublished(server.baseURL), seededTitle);
  await save(server.baseURL, "Published locally");
  await publish(server.baseURL);
  await save(server.baseURL, "Local draft");
  const draft = await readDraft(server.baseURL);

  await assert.rejects(startFoliolet(t, options), /in use by another process/);
  await assert.rejects(startFoliolet(t, { ...options, resetDatabase: true }), /in use by another process/);
  assert.equal(await readPublished(server.baseURL), "Published locally");
  await server.stop();

  server = await startFoliolet(t, options);
  await assert.rejects(startFoliolet(t, options), /in use by another process/);
  assert.equal(await readPublished(server.baseURL), "Published locally");
  assert.deepEqual(await readDraft(server.baseURL), draft);
  await server.stop();

  const manifest = join(seedDirectory, "seed.json");
  const changed = { ...JSON.parse(seedFiles[manifest]), environment: "preview" };
  await writeFile(manifest, JSON.stringify(changed));
  await assert.rejects(startFoliolet(t, options), /different seed.*--reset-database/);
  await writeFile(manifest, seedFiles[manifest]);

  server = await startFoliolet(t, options);
  assert.deepEqual(await readDraft(server.baseURL), draft);
  await server.stop();

  server = await startFoliolet(t, { ...options, resetDatabase: true });
  assert.equal(await readPublished(server.baseURL), seededTitle);
  await save(server.baseURL, "Discarded by the reset control");
  const reset = await request(server.baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  await server.stop();

  server = await startFoliolet(t, options);
  assert.equal((await readDraft(server.baseURL)).fields.title["en-US"], seededTitle);
  await server.stop();
  assert.deepEqual(await readFiles(seedDirectory), seedFiles);
});

test("state is disposable without a database file", async (t) => {
  const { seedDirectory } = await workspace(t);
  const seedFiles = await readFiles(seedDirectory);
  let server = await startFoliolet(t, { seedDirectory });
  await save(server.baseURL, "Disposable");
  await publish(server.baseURL);
  await server.stop();
  server = await startFoliolet(t, { seedDirectory });
  assert.equal(await readPublished(server.baseURL), seededTitle);
  await server.stop();
  assert.deepEqual(await readFiles(seedDirectory), seedFiles);
});

test("reopening a database file does not resume webhook jobs", async (t) => {
  const received = [];
  const receiver = createServer((req, res) => {
    req.resume();
    received.push(req.headers["x-contentful-idempotency-key"]);
    res.writeHead(503).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const subscription = {
    name: "rebuild", url: `http://127.0.0.1:${receiver.address().port}`,
    topics: ["ContentManagement.Entry.publish"],
  };
  const options = await workspace(t);

  // The first process stops while a retry is scheduled.
  let server = await startFoliolet(t, {
    ...options, webhooks: [{ ...subscription, retryPolicy: "contentful", retryDelayMs: 30000 }],
  });
  await save(server.baseURL, "First process");
  const pending = await publish(server.baseURL);
  const waiting = await inspect(server.baseURL, pending, "?wait_ms=300");
  assert.equal(waiting.status, 408);
  assert.equal((await waiting.json()).deliveries[0].attempts.length, 1);
  await server.stop();

  // Events are delivered in order, so earlier ones would arrive first.
  server = await startFoliolet(t, { ...options, webhooks: [subscription] });
  assert.equal((await inspect(server.baseURL, pending)).status, 404);
  await save(server.baseURL, "Second process");
  const current = await publish(server.baseURL);
  assert.equal((await inspect(server.baseURL, current, "?wait_ms=2000")).status, 200);
  assert.deepEqual(received, [pending, current]);
});

test("reopening a database file restores the configured webhooks", async (t) => {
  const options = await workspace(t);
  const configured = (name) => [{
    name, url: "http://127.0.0.1:9000/", topics: ["ContentManagement.Entry.publish"],
  }];
  const list = async (baseURL) => (await createClients(baseURL).management.webhook.getMany({})).items;

  let server = await startFoliolet(t, { ...options, webhooks: configured("first") });
  await save(server.baseURL, "Kept edit");
  const { webhook } = createClients(server.baseURL).management;
  await webhook.create({}, { name: "managed", url: "http://127.0.0.1:9000/", topics: ["*.*"], filters: [] });
  const [original] = await list(server.baseURL);
  await webhook.update({ webhookDefinitionId: original.sys.id }, { ...original, active: false });
  await server.stop();

  server = await startFoliolet(t, { ...options, webhooks: configured("second") });
  assert.equal((await readDraft(server.baseURL)).fields.title["en-US"], "Kept edit");
  assert.deepEqual(await list(server.baseURL), [{ ...original, name: "second" }]);
  await server.stop();

  server = await startFoliolet(t, options);
  assert.deepEqual(await list(server.baseURL), []);
});

test("a database file of v0.1.2 keeps its contents after an explicit upgrade", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-upgrade-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const source = new URL("../../testdata/upgrades/v0.1.2/", import.meta.url);
  const databaseFile = join(directory, "state.db");
  const original = new DatabaseSync(databaseFile);
  original.exec(await readFile(new URL("database.sql", source), "utf8"));
  original.close();
  const options = { seedDirectory: fileURLToPath(new URL("seed/", source)), databaseFile };
  const ids = (items) => items.map((item) => item.sys.id).sort();

  const contents = await readFile(databaseFile);
  await assert.rejects(startFoliolet(t, options), /schema version 2.*--upgrade-database/);
  assert.deepEqual(await readFile(databaseFile), contents);

  let server = await startFoliolet(t, { ...options, upgradeDatabase: true });
  let clients = createClients(server.baseURL);
  const initial = await clients.delivery.withoutLinkResolution.sync({ initial: true });
  assert.deepEqual(ids(initial.entries), ["created", "edited", "untouched"]);
  assert.deepEqual(ids(initial.assets), ["edited-image"]);
  assert.equal(initial.entries.find((item) => item.sys.id === "edited").fields.title["en-US"], "Published locally");
  const { items } = await clients.management.entry.getMany({});
  assert.deepEqual(Object.fromEntries(items.map((item) => [item.sys.id, item.fields.title["en-US"]])), {
    created: "Created and published", draft: "Never published", edited: "Unpublished edit",
    removed: "Seeded and removed", untouched: "Seeded only",
  });
  await server.stop();

  // The upgraded file needs no option, and its sync tokens survive the restart.
  server = await startFoliolet(t, options);
  clients = createClients(server.baseURL);
  const { entry, asset } = clients.management;
  await entry.publish({ entryId: "edited" }, await entry.get({ entryId: "edited" }));
  await entry.unpublish({ entryId: "untouched" });
  await asset.publish({ assetId: "edited-image" }, await asset.get({ assetId: "edited-image" }));
  const delta = await clients.delivery.withoutLinkResolution.sync({ nextSyncToken: initial.nextSyncToken });
  assert.deepEqual(delta.entries.map((item) => item.fields.title["en-US"]), ["Unpublished edit"]);
  assert.deepEqual(delta.assets.map((item) => item.fields.title["en-US"]), ["Unpublished image edit"]);
  assert.deepEqual(ids(delta.deletedEntries), ["untouched"]);
  assert.deepEqual(delta.deletedAssets, []);
});

test("a database file of v0.1.4 keeps its contents and sync state after an explicit upgrade", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-upgrade-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const upgrades = new URL("../../testdata/upgrades/", import.meta.url);
  const databaseFile = join(directory, "state.db");
  const original = new DatabaseSync(databaseFile);
  original.exec(await readFile(new URL("v0.1.4/database.sql", upgrades), "utf8"));
  original.close();
  const options = { seedDirectory: fileURLToPath(new URL("v0.1.2/seed/", upgrades)), databaseFile };

  await assert.rejects(startFoliolet(t, options), /schema version 3.*--upgrade-database/);
  let server = await startFoliolet(t, { ...options, upgradeDatabase: true });
  let { management, delivery } = createClients(server.baseURL);
  const initial = await delivery.withoutLinkResolution.sync({ initial: true, type: "Deletion" });
  assert.deepEqual(initial.deletedEntries.map((item) => item.sys.id), ["removed"]);
  assert.deepEqual(initial.deletedAssets.map((item) => item.sys.id), ["removed-image"]);
  assert.equal((await management.entry.get({ entryId: "edited" })).fields.title["en-US"], "Unpublished edit");
  const article = await management.contentType.get({ contentTypeId: "article" });
  const updated = await management.contentType.update({ contentTypeId: "article" }, { ...article, name: "Page" });
  const activated = await management.contentType.publish({ contentTypeId: "article" }, updated);
  await server.stop();

  server = await startFoliolet(t, options);
  ({ management, delivery } = createClients(server.baseURL));
  assert.deepEqual(await management.contentType.get({ contentTypeId: "article" }), activated);
  assert.equal((await delivery.getEntry("edited")).fields.title, "Published locally");
});
