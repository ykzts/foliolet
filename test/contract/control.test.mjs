import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const prefix = "/spaces/fixtures/environments/main/entries";
const path = `${prefix}/reset-example`;
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const topic = (action) => `ContentManagement.Entry.${action}`;
const control = (event, wait) => `/__foliolet/deliveries/${event}${wait ? `?wait_ms=${wait}` : ""}`;
const create = async (baseURL, title) => request(baseURL, path, {
  method: "PUT",
  headers: { ...cma, "X-Contentful-Content-Type": "article" },
  body: JSON.stringify({ fields: { title: { "en-US": title, "en-GB": title, "fr-CA": title } } }),
});
const publish = async (baseURL) => request(baseURL, `${path}/published`, {
  method: "PUT", headers: { ...cma, "X-Contentful-Version": "1" },
});

test("loopback controls wait for specific outcomes and reset queued jobs between independent runs", { timeout: 6000 }, async (t) => {
  const received = [];
  const entered = Promise.withResolvers();
  const release = Promise.withResolvers();
  t.after(() => release.resolve());
  let holdFirstPublication = true;
  const receiver = createServer(async (req, res) => {
    req.resume();
    const action = req.headers["x-contentful-topic"];
    received.push([action, req.url.split("?")[0]]);
    if (holdFirstPublication && action === topic("publish") && req.url === "/observe") {
      holdFirstPublication = false;
      entered.resolve();
      await release.promise;
    }
    res.writeHead(req.url.startsWith("/failure") ? 503 : 204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const target = `http://127.0.0.1:${receiver.address().port}`;

  const { baseURL } = await startFoliolet(t, {
    seedDirectory,
    webhooks: [
      { name: "observer", url: `${target}/observe`, topics: [topic("publish"), topic("save")] },
      { name: "failure", url: `${target}/failure?token=secret`, topics: [topic("publish")] },
    ],
  });
  const { baseURL: otherURL } = await startFoliolet(t, { seedDirectory });
  assert.notEqual(otherURL.port, baseURL.port);
  assert.equal((await create(otherURL, "Other process")).status, 201);
  const other = await publish(otherURL);
  assert.equal(other.status, 200);

  let result = await create(baseURL, "First run");
  assert.equal(result.status, 201);
  assert.equal((await result.json()).sys.version, 1);
  result = await publish(baseURL);
  assert.equal(result.status, 200);
  const first = result.headers.get("x-foliolet-event");
  assert.ok(first);
  assert.equal((await request(otherURL, control(first))).status, 404);
  assert.equal((await request(baseURL, control(other.headers.get("x-foliolet-event")))).status, 404);
  await entered.promise;

  const waiting = await request(baseURL, control(first, 20));
  assert.equal(waiting.status, 408);
  assert.deepEqual(await waiting.json(), {
    eventId: first, topic: topic("publish"), outcome: "timeout", deliveries: [
      { subscription: "observer", outcome: "pending", attempts: [] },
      { subscription: "failure", outcome: "pending", attempts: [] },
    ],
  });

  const queued = await request(baseURL, path, {
    method: "PUT", headers: { ...cma, "X-Contentful-Version": "2" }, body: '{"fields":{}}',
  });
  assert.equal(queued.status, 200);
  const queuedID = queued.headers.get("x-foliolet-event");
  assert.equal((await (await request(baseURL, control(queuedID))).json()).outcome, "pending");

  assert.equal((await request(baseURL, "/__foliolet/reset", { method: "POST" })).status, 403);
  let resetDone = false;
  // A probe that holds the mutation lock makes the reset return 409. Retry until
  // the reset gets the lock between probes.
  const startReset = async () => {
    while (true) {
      const res = await request(baseURL, "/__foliolet/reset", {
        method: "POST", headers: { "X-Foliolet-Control": "reset" },
      });
      if (res.status !== 409) {
        resetDone = true;
        return res;
      }
      await res.body.cancel();
    }
  };
  const reset = startReset();
  // Probe for the mutation gate to confirm the reset has started while the
  // receiver is still active. Outside a reset this malformed write is 400.
  let gate = false;
  for (let attempt = 0; attempt < 100; attempt++) {
    const probe = await request(baseURL, `${path}?unsupported=1`, {
      method: "PUT", headers: cma, body: '{"fields":{}}',
    });
    if (probe.status === 503) {
      gate = true;
      break;
    }
    assert.equal(probe.status, 400);
    await delay(5);
  }
  assert.equal(gate, true);
  assert.equal(resetDone, false);
  assert.equal((await request(baseURL, path)).status, 200);
  assert.equal((await request(baseURL, "/__foliolet/readyz")).status, 503);
  assert.equal((await request(baseURL, "/__foliolet/livez")).status, 204);
  release.resolve();
  assert.equal((await reset).status, 204);
  assert.equal((await request(baseURL, "/__foliolet/readyz")).status, 204);
  assert.equal((await request(baseURL, path, { headers: cma })).status, 404);
  assert.equal((await request(baseURL, path)).status, 404);
  assert.equal((await request(baseURL, control(first))).status, 404);
  assert.equal((await request(baseURL, control(queuedID))).status, 404);
  assert.equal((await (await request(otherURL, path)).json()).fields.title, "Other process");
  assert.deepEqual(received, [[topic("publish"), "/observe"]]);

  result = await create(baseURL, "Second run");
  assert.equal(result.status, 201);
  assert.equal((await result.json()).sys.version, 1);
  const creation = result.headers.get("x-foliolet-event");
  const noTargets = await request(baseURL, control(creation, 1000));
  assert.equal(noTargets.status, 200);
  assert.deepEqual(await noTargets.json(), {
    eventId: creation, topic: topic("create"), outcome: "success", deliveries: [],
  });

  result = await publish(baseURL);
  assert.equal(result.status, 200);
  assert.equal((await result.json()).sys.publishedCounter, 1);
  const second = result.headers.get("x-foliolet-event");
  assert.ok(second && second !== first);
  const outcome = await request(baseURL, control(second, 1000));
  assert.equal(outcome.status, 200);
  const payload = await outcome.json();
  assert.deepEqual(payload, {
    eventId: second, topic: topic("publish"), outcome: "failed", deliveries: [
      {
        subscription: "observer", outcome: "success", httpStatus: 204,
        attempts: [{ attempt: 1, outcome: "success", httpStatus: 204 }],
      },
      {
        subscription: "failure", outcome: "failed", httpStatus: 503,
        attempts: [{ attempt: 1, outcome: "failed", httpStatus: 503 }],
      },
    ],
  });
  assert.deepEqual(received, [
    [topic("publish"), "/observe"], [topic("publish"), "/observe"], [topic("publish"), "/failure"],
  ]);
});
