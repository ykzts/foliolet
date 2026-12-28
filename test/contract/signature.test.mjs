import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { verifyRequest } from "@contentful/node-apps-toolkit";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const entries = "/spaces/fixtures/environments/main/entries";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const createSecret = () => randomBytes(32).toString("hex");
const signatureHeaders = ["x-contentful-signature", "x-contentful-signed-headers", "x-contentful-timestamp"];

// The receiver keeps each request in the form that verifyRequest expects. It
// answers with the scripted responses in order, then with 204. A short pause
// gives every later attempt another millisecond in its timestamp.
async function startReceiver(t, responses = []) {
  const received = [];
  const receiver = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    received.push({
      method: req.method, path: req.url, headers: req.headers, body: Buffer.concat(chunks).toString("utf8"),
    });
    const [status, headers] = responses[received.length - 1] ?? [204];
    await delay(5);
    res.writeHead(status, headers).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => {
    receiver.close();
    receiver.closeAllConnections();
  });
  return { received, url: `http://127.0.0.1:${receiver.address().port}` };
}

const subscription = (url, options) => ({
  name: "signed", url, topics: ["ContentManagement.Entry.create"], ...options,
});

// Creates an entry and waits until its deliveries are complete.
async function createEntry(baseURL, id, title = "Signed") {
  const response = await request(baseURL, `${entries}/${id}`, {
    method: "PUT",
    headers: { ...cma, "X-Contentful-Content-Type": "article" },
    body: JSON.stringify({ fields: { title: { "en-US": title } } }),
  });
  assert.equal(response.status, 201);
  const event = response.headers.get("x-foliolet-event");
  const report = await request(baseURL, `/__foliolet/deliveries/${event}?wait_ms=4000`);
  assert.equal(report.status, 200);
  return report.text();
}

function assertUnsigned({ headers }) {
  for (const name of signatureHeaders) assert.equal(headers[name], undefined);
}

test("the official toolkit verifies signed deliveries", async (t) => {
  const secret = createSecret();
  const paths = [
    "/", "/plain", "/?", "/hook?token=a%20b&tag=x,y&tag=z+1", "/hook?a=1?b=2", "/a%20b/c%2Fd?q=%E2%9C%93",
    "/caf\u00e9?q=\u6771\u4eac", "/a;b=c/(d)!*'$&+@:~?q=[1]|{2}'(3)!*~/:@$;",
  ];
  const { received, url } = await startReceiver(t);
  const { baseURL } = await startFoliolet(t, {
    seedDirectory, signingSecret: secret,
    webhooks: paths.map((path, index) => ({ ...subscription(url + path), name: `path ${index}` })),
  });
  const title = "Gr\u00fc\u00dfe \u6771\u4eac \u{1F680} <&> \u2028";
  await createEntry(baseURL, "signed", title);

  assert.equal(received.length, paths.length);
  for (const delivery of received) {
    assert.equal(delivery.method, "POST");
    assert.equal(JSON.parse(delivery.body).fields.title["en-US"], title);
    assert.match(delivery.headers["x-contentful-signature"], /^[0-9a-f]{64}$/);
    assert.deepEqual(delivery.headers["x-contentful-signed-headers"].split(","), [
      "content-type", "x-contentful-idempotency-key", "x-contentful-signed-headers",
      "x-contentful-timestamp", "x-contentful-topic",
    ]);
    assert.ok(verifyRequest(secret, delivery), `signature for ${delivery.path}`);
  }

  // Every signed part and the secret affect the result.
  const delivery = received.find(({ path }) => path.startsWith("/hook?token"));
  assert.equal(verifyRequest(createSecret(), delivery), false);
  for (const changed of [
    { method: "PUT" },
    { path: "/hook?token=other" },
    { body: `${delivery.body} ` },
    { headers: { ...delivery.headers, "x-contentful-topic": "ContentManagement.Entry.delete" } },
    { headers: { ...delivery.headers, "x-contentful-timestamp": String(Date.now() + 1000) } },
  ]) {
    assert.equal(verifyRequest(secret, { ...delivery, ...changed }), false);
  }
});

test("retries, duplicates, and redirects have their own signatures", async (t) => {
  const secret = createSecret();
  const { received, url } = await startReceiver(t, [[500], [200], [307, { Location: "/moved?from=hook" }]]);
  const { baseURL } = await startFoliolet(t, {
    seedDirectory, signingSecret: secret,
    webhooks: [subscription(`${url}/hook`, { retryPolicy: "contentful", retryDelayMs: 200, duplicates: 1 })],
  });
  await createEntry(baseURL, "repeated");

  assert.deepEqual(received.map(({ path }) => path), ["/hook", "/hook", "/hook", "/moved?from=hook"]);
  assert.equal(new Set(received.map(({ headers }) => headers["x-contentful-idempotency-key"])).size, 1);
  assert.equal(new Set(received.map(({ body }) => body)).size, 1);
  const timestamps = received.map(({ headers }) => Number(headers["x-contentful-timestamp"]));
  assert.deepEqual(timestamps, [...new Set(timestamps)].toSorted((a, b) => a - b));
  assert.ok(timestamps[1] - timestamps[0] >= 200);
  assert.equal(new Set(received.map(({ headers }) => headers["x-contentful-signature"])).size, 4);
  for (const delivery of received) assert.ok(verifyRequest(secret, delivery));
});

test("a setup script manages the signing secret without reading it back", async (t) => {
  const [initial, replacement, last] = [createSecret(), `${"+/=_-aZ9".repeat(7)}AbCd0123`, createSecret()];
  const { received, url } = await startReceiver(t, [[204], [503]]);
  const { baseURL, stopAndReadStderr } = await startFoliolet(t, {
    seedDirectory, signingSecret: initial, webhooks: [subscription(url)],
  });
  const { webhook } = createClients(baseURL).management;
  const outputs = [];
  const keep = (value) => {
    outputs.push(typeof value === "string" ? value : JSON.stringify(value));
    return value;
  };

  const configured = keep(await webhook.getSigningSecret({}));
  assert.equal(configured.sys.type, "WebhookSigningSecret");
  assert.equal(configured.sys.space.sys.id, "fixtures");
  assert.equal(configured.redactedValue, initial.slice(-4));
  keep(await createEntry(baseURL, "initial"));
  assert.ok(verifyRequest(initial, received.at(-1)));

  const replaced = keep(await webhook.upsertSigningSecret({}, { value: replacement }));
  assert.equal(replaced.redactedValue, "0123");
  assert.equal(replaced.sys.version, 2);
  assert.deepEqual(keep(await webhook.getSigningSecret({})), replaced);
  keep(await createEntry(baseURL, "replaced"));
  assert.ok(verifyRequest(replacement, received.at(-1)));
  assert.equal(verifyRequest(initial, received.at(-1)), false);

  for (const payload of [
    {}, { value: null }, { value: last.slice(1) }, { value: `${last}0` }, { value: `${last.slice(1)}\n` },
    { value: `${last.slice(1)}\u00e9` }, { value: [last] }, { value: last, [last]: true },
  ]) {
    await assert.rejects(webhook.upsertSigningSecret({}, payload), (error) => {
      assert.equal(error.name, "BadRequest");
      const { message } = JSON.parse(error.message);
      assert.doesNotMatch(message, new RegExp(last.slice(1)));
      return true;
    });
  }
  assert.deepEqual(await webhook.getSigningSecret({}), replaced);

  await webhook.deleteSigningSecret({});
  await assert.rejects(webhook.getSigningSecret({}), { name: "NotFound" });
  await assert.rejects(webhook.deleteSigningSecret({}), { name: "NotFound" });
  keep(await createEntry(baseURL, "deleted"));
  assertUnsigned(received.at(-1));
  assert.equal(keep(await webhook.upsertSigningSecret({}, { value: last })).sys.version, 1);

  const reset = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  assert.deepEqual(await webhook.getSigningSecret({}), configured);
  await createEntry(baseURL, "reset");
  assert.ok(verifyRequest(initial, received.at(-1)));

  const stderr = await stopAndReadStderr();
  assert.match(stderr, /webhook "signed" event \d+ failed: HTTP 503/);
  for (const output of [...outputs, stderr]) {
    for (const secret of [initial, replacement, last]) assert.ok(!output.includes(secret));
  }
});

test("a retry uses the secret that replaced the one of the first attempt", async (t) => {
  const [initial, replacement] = [createSecret(), createSecret()];
  const { received, url } = await startReceiver(t, [[500]]);
  const { baseURL } = await startFoliolet(t, {
    seedDirectory, signingSecret: initial,
    webhooks: [subscription(url, { retryPolicy: "contentful", retryDelayMs: 500 })],
  });
  const completed = createEntry(baseURL, "rotated");
  while (received.length === 0) await delay(5);
  await createClients(baseURL).management.webhook.upsertSigningSecret({}, { value: replacement });
  await completed;
  assert.equal(received.length, 2);
  assert.ok(verifyRequest(initial, received[0]));
  assert.ok(verifyRequest(replacement, received[1]));
});

test("a restart uses only the secret of the new process", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-signature-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const databaseFile = join(directory, "state.db");
  const [initial, managed] = [createSecret(), createSecret()];
  const { received, url } = await startReceiver(t);
  const options = { seedDirectory, databaseFile, webhooks: [subscription(url)] };

  let server = await startFoliolet(t, { ...options, signingSecret: initial });
  await createClients(server.baseURL).management.webhook.upsertSigningSecret({}, { value: managed });
  await createEntry(server.baseURL, "before");
  assert.ok(verifyRequest(managed, received.at(-1)));
  await server.stop();
  const stored = await readFile(databaseFile, "latin1");
  assert.ok(!stored.includes(initial) && !stored.includes(managed));

  server = await startFoliolet(t, options);
  await assert.rejects(createClients(server.baseURL).management.webhook.getSigningSecret({}), { name: "NotFound" });
  await createEntry(server.baseURL, "after");
  assertUnsigned(received.at(-1));
});

test("startup rejects a malformed secret without printing it", async (t) => {
  const secret = createSecret();
  for (const signingSecret of ["", secret.slice(1), `${secret}\n`, `${secret.slice(1)}!`]) {
    await assert.rejects(startFoliolet(t, { seedDirectory, signingSecret }), ({ message }) => {
      assert.match(message, /FOLIOLET_WEBHOOK_SIGNING_SECRET must have exactly 64 characters/);
      assert.ok(!message.includes(secret.slice(1)));
      return true;
    });
  }
});
