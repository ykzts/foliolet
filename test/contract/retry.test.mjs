import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const path = "/spaces/fixtures/environments/main/entries/retry-example";
const topic = "ContentManagement.Entry.publish";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const title = { "en-US": "Retry", "en-GB": "Retry", "fr-CA": "Retry" };

// Each script lists the receiver's responses in order. Null holds the request
// open until the client gives up. An exhausted script returns 204.
async function startScripted(t, scripts) {
  const received = Object.fromEntries(Object.keys(scripts).map((name) => [name, []]));
  const receiver = createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    const name = req.url.slice(1);
    const { responses } = scripts[name];
    const status = received[name].length < responses.length ? responses[received[name].length] : 204;
    received[name].push({ key: req.headers["x-contentful-idempotency-key"], topic: req.headers["x-contentful-topic"], body });
    if (status !== null) res.writeHead(status).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => {
    receiver.close();
    receiver.closeAllConnections();
  });
  const { baseURL } = await startFoliolet(t, {
    seedDirectory,
    webhooks: Object.entries(scripts).map(([name, { responses, ...policy }]) => ({
      name, url: `http://127.0.0.1:${receiver.address().port}/${name}`, topics: [topic], ...policy,
    })),
  });
  return { baseURL, received };
}

async function publish(baseURL) {
  const created = await request(baseURL, path, {
    method: "PUT",
    headers: { ...cma, "X-Contentful-Content-Type": "article" },
    body: JSON.stringify({ fields: { title } }),
  });
  assert.equal(created.status, 201);
  const published = await request(baseURL, `${path}/published`, {
    method: "PUT", headers: { ...cma, "X-Contentful-Version": "1" },
  });
  assert.equal(published.status, 200);
  return published.headers.get("x-foliolet-event");
}

const inspect = (baseURL, event, query = "") => request(baseURL, `/__foliolet/deliveries/${event}${query}`);

test("webhooks retry, time out, and replay the same event as configured", async (t) => {
  const retry = { retryPolicy: "contentful", retryDelayMs: 20 };
  const { baseURL, received } = await startScripted(t, {
    recovers: { ...retry, responses: [500, 429, 200] },
    exhausted: { ...retry, responses: [500, 502, 503] },
    rejected: { ...retry, responses: [400] },
    timeout: { ...retry, timeoutMs: 100, responses: [null] },
    duplicate: { ...retry, duplicates: 1, responses: [200, 200] },
    single: { responses: [500] },
  });
  const event = await publish(baseURL);
  const response = await inspect(baseURL, event, "?wait_ms=4000");
  assert.equal(response.status, 200);
  const { outcome, deliveries } = await response.json();
  assert.equal(outcome, "failed");
  assert.deepEqual(deliveries, [
    {
      subscription: "recovers", outcome: "success", httpStatus: 200, attempts: [
        { attempt: 1, outcome: "failed", httpStatus: 500 },
        { attempt: 2, outcome: "failed", httpStatus: 429 },
        { attempt: 3, outcome: "success", httpStatus: 200 },
      ],
    },
    {
      subscription: "exhausted", outcome: "failed", httpStatus: 503, attempts: [
        { attempt: 1, outcome: "failed", httpStatus: 500 },
        { attempt: 2, outcome: "failed", httpStatus: 502 },
        { attempt: 3, outcome: "failed", httpStatus: 503 },
      ],
    },
    {
      subscription: "rejected", outcome: "failed", httpStatus: 400, attempts: [
        { attempt: 1, outcome: "failed", httpStatus: 400 },
      ],
    },
    {
      subscription: "timeout", outcome: "failed", attempts: [{ attempt: 1, outcome: "timeout" }],
    },
    {
      subscription: "duplicate", outcome: "success", httpStatus: 200, attempts: [
        { attempt: 1, outcome: "success", httpStatus: 200 },
        { attempt: 2, outcome: "success", httpStatus: 200, duplicate: true },
      ],
    },
    {
      subscription: "single", outcome: "failed", httpStatus: 500, attempts: [
        { attempt: 1, outcome: "failed", httpStatus: 500 },
      ],
    },
  ]);

  // Every attempt repeats the event ID, topic, and exact payload.
  const [first] = received.recovers;
  assert.equal(first.key, event);
  assert.equal(first.topic, topic);
  assert.equal(JSON.parse(first.body).sys.id, "retry-example");
  for (const { subscription, attempts } of deliveries) {
    assert.deepEqual(received[subscription], attempts.map(() => first));
  }
});

test("reset cancels a scheduled retry before returning", async (t) => {
  const retryDelayMs = 1000;
  const { baseURL, received } = await startScripted(t, {
    held: { retryPolicy: "contentful", retryDelayMs, responses: [503] },
  });
  const event = await publish(baseURL);
  const waiting = await inspect(baseURL, event, "?wait_ms=200");
  assert.equal(waiting.status, 408);
  const report = await waiting.json();
  assert.equal(report.outcome, "timeout");
  assert.deepEqual(report.deliveries, [{
    subscription: "held", outcome: "pending", attempts: [{ attempt: 1, outcome: "failed", httpStatus: 503 }],
  }]);

  const reset = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  assert.equal((await inspect(baseURL, event)).status, 404);
  await delay(retryDelayMs + 200);
  assert.equal(received.held.length, 1);

  const next = await publish(baseURL);
  assert.notEqual(next, event);
  const outcome = await inspect(baseURL, next, "?wait_ms=1000");
  assert.equal(outcome.status, 200);
  assert.equal((await outcome.json()).outcome, "success");
  assert.deepEqual(received.held.map(({ key }) => key), [event, next]);
});
