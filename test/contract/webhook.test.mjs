import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { createClients, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const topic = (action) => `ContentManagement.Entry.${action}`;
const actions = ["create", "save", "publish", "unpublish", "delete"];
const fields = (title) => ({ title: { "en-US": title, "en-GB": title, "fr-CA": title } });

async function listen(t, handler) {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => server.close());
  return { server, url: `http://127.0.0.1:${server.address().port}` };
}

async function waitFor(predicate) {
  for (let elapsed = 0; elapsed < 5000; elapsed += 20) {
    if (predicate()) return;
    await delay(20);
  }
  assert.fail("Timed out waiting for webhook delivery");
}

test("webhooks deliver selected committed transitions and record unavailable receivers", async (t) => {
  let delivery;
  const received = [];
  const observed = [];
  const selective = [];
  const forbidden = [];
  const failures = [];
  const redirectTarget = await listen(t, (req, res) => {
    forbidden.push(req.url);
    res.writeHead(204).end();
  });
  const unavailable = await listen(t, (_req, res) => res.writeHead(204).end());
  const closed = once(unavailable.server, "close");
  unavailable.server.close();
  await closed;

  const receiver = await listen(t, async (req, res) => {
    try {
      let body = "";
      for await (const chunk of req) body += chunk;
      const event = { method: req.method, headers: req.headers, payload: JSON.parse(body) };
      if (req.url === "/redirect") {
        res.writeHead(307, { Location: `${redirectTarget.url}/forbidden` }).end();
        return;
      }
      if (req.url === "/selected") {
        selective.push(event);
      } else {
        const action = req.headers["x-contentful-topic"];
        if (action === topic("publish") || action === topic("unpublish")) {
          // Query from inside the receiver while the dispatch request is open.
          const result = await delivery.getEntries({ "sys.id": "webhook-entry" });
          observed.push([action, result.items.map((entry) => entry.fields.title)]);
        }
        received.push(event);
      }
      res.writeHead(204).end();
    } catch (error) {
      failures.push(error);
      res.writeHead(500).end();
    }
  });

  const { baseURL, stopAndReadStderr } = await startFoliolet(t, {
    seedDirectory,
    webhooks: [
      { name: "all", url: receiver.url, topics: actions.map(topic) },
      { name: "unavailable", url: `${unavailable.url}/?token=private-value`, topics: [topic("publish")] },
      { name: "redirect", url: `${receiver.url}/redirect`, topics: [topic("publish")] },
      { name: "selected", url: `${receiver.url}/selected`, topics: [topic("publish"), topic("delete")] },
    ],
  });
  const clients = createClients(baseURL, { managementType: "legacy" });
  delivery = clients.delivery;
  const environment = await (await clients.management.getSpace("fixtures")).getEnvironment("main");
  const draft = await environment.createEntryWithId("article", "webhook-entry", { fields: {} });
  await assert.rejects(draft.publish(), { name: "ValidationFailed" });
  const edited = await environment.getEntry("webhook-entry");
  edited.fields = fields("Committed title");
  const saved = await edited.update();
  await assert.rejects(draft.publish(), { name: "VersionMismatch" });

  const published = await saved.publish();
  await waitFor(() => selective.length === 1);
  const unpublished = await published.unpublish();
  await waitFor(() => received.length === 4);

  await unpublished.delete();
  await waitFor(() => selective.length === 2);
  assert.deepEqual(failures, []);
  assert.deepEqual(forbidden, []);
  assert.deepEqual(received.map((event) => event.headers["x-contentful-topic"]), actions.map(topic));
  assert.deepEqual(selective.map((event) => event.headers["x-contentful-topic"]), [
    topic("publish"), topic("delete"),
  ]);
  assert.deepEqual(observed, [
    [topic("publish"), ["Committed title"]],
    [topic("unpublish"), []],
  ]);
  for (const event of received) {
    assert.equal(event.method, "POST");
    assert.equal(event.headers["content-type"], "application/vnd.contentful.management.v1+json");
    const { sys } = event.payload;
    assert.equal(sys.id, "webhook-entry");
    const timestamp = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/;
    assert.match(sys.updatedAt, timestamp);
    if (sys.type === "Entry") assert.match(sys.createdAt, timestamp);
    if (event.headers["x-contentful-topic"] === topic("publish")) {
      assert.match(sys.firstPublishedAt, timestamp);
      assert.match(sys.publishedAt, timestamp);
    }
  }
  assert.deepEqual(received[0].payload.fields, {});
  assert.deepEqual(received[1].payload.fields, fields("Committed title"));
  assert.deepEqual(received[2].payload.fields, fields("Committed title"));
  for (const { payload } of received.slice(0, 3)) {
    assert.deepEqual(payload.metadata, { tags: [], concepts: [] });
  }
  for (const { payload } of received.slice(3)) {
    assert.deepEqual(Object.keys(payload), ["sys"]);
    assert.equal(payload.sys.type, "DeletedEntry");
  }
  const keys = received.map((event) => event.headers["x-contentful-idempotency-key"]);
  assert.ok(keys.every(Boolean));
  assert.equal(new Set(keys).size, received.length);
  assert.equal(selective[0].headers["x-contentful-idempotency-key"], keys[2]);
  const stderr = await stopAndReadStderr();
  assert.match(stderr, /webhook "unavailable" event \d+ failed: request error/);
  assert.match(stderr, /webhook "redirect" event \d+ failed: HTTP 307/);
  assert.doesNotMatch(stderr, /private-value/);
});
