import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const environmentFilter = (id) => ({ equals: [{ doc: "sys.environment.sys.id" }, id] });
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const entries = "/spaces/fixtures/environments/main/entries";

// The receiver records a path and topic for each request. While a gate is set,
// it holds the response so that later events stay queued.
async function start(t, webhooks) {
  const state = { received: [], gate: undefined };
  const receiver = createServer(async (req, res) => {
    req.resume();
    state.received.push(`${req.url} ${req.headers["x-contentful-topic"].replace("ContentManagement.", "")}`);
    await state.gate;
    res.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => {
    receiver.close();
    receiver.closeAllConnections();
  });
  const url = `http://127.0.0.1:${receiver.address().port}`;
  const { baseURL } = await startFoliolet(t, { seedDirectory, webhooks: webhooks?.(url) });
  return { baseURL, state, url };
}

async function createEntry(baseURL, id) {
  const response = await request(baseURL, `${entries}/${id}`, {
    method: "PUT", headers: { ...cma, "X-Contentful-Content-Type": "article" }, body: '{"fields":{}}',
  });
  assert.equal(response.status, 201);
  return response.headers.get("x-foliolet-event");
}

// Waits for the event, then lists its subscriptions.
async function subscribers(baseURL, event) {
  const response = await request(baseURL, `/__foliolet/deliveries/${event}?wait_ms=4000`);
  assert.equal(response.status, 200);
  const { outcome, deliveries } = await response.json();
  assert.equal(outcome, "success");
  return deliveries.map(({ subscription }) => subscription);
}

const reset = (baseURL) => request(baseURL, "/__foliolet/reset", {
  method: "POST", headers: { "X-Foliolet-Control": "reset" },
});

test("a setup script provisions a webhook with the Management SDK", async (t) => {
  const { baseURL, state, url } = await start(t);
  const { management } = createClients(baseURL, { managementType: "legacy" });
  const space = await management.getSpace("fixtures");
  assert.deepEqual((await space.getWebhooks()).items, []);

  const definition = {
    name: "Rebuild", url: `${url}/rebuild`, topics: ["Entry.create", "Asset.*"], filters: [environmentFilter("main")],
  };
  const created = await space.createWebhookWithId("rebuild", definition);
  assert.equal(created.sys.type, "WebhookDefinition");
  assert.equal(created.sys.version, 1);
  assert.equal(created.sys.space.sys.id, "fixtures");
  assert.equal(created.active, true);
  await assert.rejects(space.createWebhookWithId("rebuild", definition), { name: "Conflict" });
  // Without filters, a webhook applies only to the master environment.
  const elsewhere = await space.createWebhook({ name: "Master only", url: `${url}/master`, topics: ["*.*"] });
  assert.match(elsewhere.sys.id, /^[A-Z0-9]+$/);
  assert.deepEqual((await space.getWebhooks()).items.map(({ sys }) => sys.id), ["rebuild", elsewhere.sys.id]);

  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "first")), ["Rebuild"]);
  const deleted = await request(baseURL, `${entries}/first`, { method: "DELETE", headers: cma });
  assert.equal(deleted.status, 204);
  assert.deepEqual(await subscribers(baseURL, deleted.headers.get("x-foliolet-event")), []);

  const stale = await space.getWebhook("rebuild");
  const current = await space.getWebhook("rebuild");
  current.active = false;
  const inactive = await current.update();
  assert.equal(inactive.sys.version, 2);
  assert.equal(inactive.active, false);
  assert.deepEqual(inactive.filters, definition.filters);
  stale.url = `${url}/stale`;
  await assert.rejects(stale.update(), { name: "VersionMismatch" });
  assert.equal((await space.getWebhook("rebuild")).url, definition.url);
  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "second")), []);

  inactive.active = true;
  inactive.url = `${url}/moved`;
  const active = await inactive.update();
  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "third")), ["Rebuild"]);
  await active.delete();
  await assert.rejects(space.getWebhook("rebuild"), { name: "NotFound" });
  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "fourth")), []);
  assert.deepEqual(state.received, ["/rebuild Entry.create", "/moved Entry.create"]);

  assert.equal((await reset(baseURL)).status, 204);
  assert.deepEqual((await space.getWebhooks()).items, []);
});

test("updates that omit the active state keep a webhook inactive", async (t) => {
  const { baseURL, url } = await start(t);
  const { management } = createClients(baseURL);
  const definition = { name: "Paused", url, topics: ["*.*"], filters: [] };
  const { sys } = await management.webhook.create({}, { ...definition, active: false });
  const updated = await management.webhook.update({ webhookDefinitionId: sys.id }, { ...definition, name: "Renamed", sys });
  assert.equal(updated.name, "Renamed");
  assert.equal(updated.active, false);
  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "paused")), []);
});

test("configured and managed webhooks share changes, queued events, and reset", async (t) => {
  const { baseURL, state, url } = await start(t, (receiver) => [{
    name: "configured", url: `${receiver}/configured`, topics: ["ContentManagement.Entry.create"], duplicates: 1,
  }]);
  const { management } = createClients(baseURL);
  const original = await management.webhook.getMany({});
  assert.equal(original.total, 1);
  const [configured] = original.items;
  assert.equal(configured.sys.id, "static-1");
  assert.deepEqual(configured.topics, ["Entry.create"]);
  assert.deepEqual(configured.filters, []);
  const managed = await management.webhook.create({}, {
    name: "managed", url: `${url}/managed`, topics: ["*.create"], filters: [],
  });

  // Changes made while events are queued apply only to later events.
  const gate = Promise.withResolvers();
  t.after(() => gate.resolve());
  state.gate = gate.promise;
  const held = await createEntry(baseURL, "held");
  const queued = await createEntry(baseURL, "queued");
  await management.webhook.update({ webhookDefinitionId: "static-1" }, {
    ...configured, name: "renamed", url: `${url}/renamed`,
  });
  await management.webhook.delete({ webhookDefinitionId: managed.sys.id });
  const later = await createEntry(baseURL, "later");
  state.gate = undefined;
  gate.resolve();
  assert.deepEqual(await subscribers(baseURL, held), ["configured", "managed"]);
  assert.deepEqual(await subscribers(baseURL, queued), ["configured", "managed"]);
  // The update keeps the configured number of duplicates.
  assert.deepEqual(await subscribers(baseURL, later), ["renamed"]);
  assert.deepEqual(state.received.toSorted(), [
    ...Array(4).fill("/configured Entry.create"),
    ...Array(2).fill("/managed Entry.create"),
    ...Array(2).fill("/renamed Entry.create"),
  ]);

  await management.webhook.delete({ webhookDefinitionId: "static-1" });
  assert.equal((await management.webhook.getMany({})).total, 0);
  assert.equal((await reset(baseURL)).status, 204);
  assert.deepEqual(await management.webhook.getMany({}), original);
  assert.deepEqual(await subscribers(baseURL, await createEntry(baseURL, "held")), ["configured"]);
});

test("unsupported webhook features are rejected without creating a subscription", async (t) => {
  const { baseURL, url } = await start(t);
  const { management } = createClients(baseURL);
  const definition = { name: "Rejected", url, topics: ["Entry.publish"], filters: [] };
  for (const unsupported of [
    { url: "https://receiver.example/" },
    { topics: ["Entry.publish", "ContentType.publish"] },
    { filters: [{ equals: [{ doc: "sys.contentType.sys.id" }, "article"] }] },
    { headers: [{ key: "X-Token", value: "synthetic", secret: true }] },
    { httpBasicUsername: "user", httpBasicPassword: "synthetic" },
    { transformation: { method: "GET" } },
  ]) {
    await assert.rejects(management.webhook.create({}, { ...definition, ...unsupported }), { name: "BadRequest" });
  }
  await assert.rejects(management.webhook.upsertSigningSecret({}, { value: "0".repeat(64) }), { name: "BadRequest" });
  await assert.rejects(management.webhook.getHealthStatus({ webhookDefinitionId: "any" }), { name: "BadRequest" });
  assert.equal((await management.webhook.getMany({})).total, 0);
});
