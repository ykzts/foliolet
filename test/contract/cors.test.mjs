import assert from "node:assert/strict";
import { createServer } from "node:http";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const origin = "http://localhost:3000";
const routes = ["/spaces/fixtures", scope].flatMap((prefix) => (
  ["entries", "entries/intro", "assets", "assets/intro", "sync?initial=true"].map((path) => `${prefix}/${path}`)
));

const preflight = (baseURL, path, method, headers) => request(baseURL, path, {
  method: "OPTIONS",
  headers: {
    origin,
    "access-control-request-method": method,
    ...headers && { "access-control-request-headers": headers.join(",") },
  },
});

function assertNoCORS(response, label) {
  const names = [...response.headers.keys()].filter((name) => name.startsWith("access-control-"));
  assert.deepEqual(names, [], label);
}

// Records what the SDK sends, without the headers that browsers set themselves.
async function sdkHeaders(t) {
  const names = new Set();
  const server = createServer((incoming, response) => {
    Object.keys(incoming.headers).forEach((name) => names.add(name));
    response.setHeader("content-type", "application/json");
    response.end('{"sys":{"type":"Array"},"items":[]}');
  });
  await new Promise((ready) => server.listen(0, "127.0.0.1", ready));
  t.after(() => new Promise((closed) => {
    server.close(closed);
    server.closeAllConnections();
  }));
  const { delivery } = createClients(new URL(`http://127.0.0.1:${server.address().port}`));
  await delivery.getEntries();
  await delivery.withLocaleBasedPublishing.getAssets();
  const setByBrowser = ["accept", "accept-encoding", "connection", "host", "user-agent"];
  return [...names].filter((name) => !setByBrowser.includes(name)).sort();
}

test("web pages on any origin can read delivery responses", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  for (const [path, status] of [
    ...routes.map((route) => [route, 200]),
    [`${scope}/entries/missing`, 404],
    ["/spaces/unknown/entries", 404],
    [`${scope}/assets?unsupported=1`, 400],
    [`${scope}/entries?locale=xx`, 400],
    [`${scope}/sync?sync_token=invalid`, 400],
  ]) {
    const response = await request(baseURL, path, { headers: { origin } });
    assert.equal(response.status, status, path);
    assert.equal(response.headers.get("access-control-allow-origin"), "*", path);
  }
});

test("preflights allow the headers that the Delivery SDK sends", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const headers = await sdkHeaders(t);
  for (const name of ["authorization", "x-contentful-locale-based-publishing", "x-contentful-user-agent"]) {
    assert.ok(headers.includes(name), `the SDK sent ${headers}`);
  }
  // A preflight succeeds for a missing resource so that the page can read the error.
  for (const path of [...routes, "/spaces/unknown/entries"]) {
    for (const method of ["GET", "HEAD"]) {
      const response = await preflight(baseURL, path, method, headers);
      assert.equal(response.status, 204, path);
      assert.equal(response.headers.get("access-control-allow-origin"), "*", path);
      assert.ok(response.headers.get("access-control-allow-methods").split(", ").includes(method), path);
      const allowed = response.headers.get("access-control-allow-headers").toLowerCase().split(", ");
      assert.deepEqual(headers.filter((name) => !allowed.includes(name)), [], path);
    }
  }
});

test("cross-origin access does not extend beyond delivery reads", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  for (const [path, method] of [
    [`${scope}/entries`, "POST"],
    [`${scope}/entries/intro`, "PUT"],
    [`${scope}/assets/intro`, "DELETE"],
  ]) {
    const response = await preflight(baseURL, path, method, ["content-type"]);
    assert.equal(response.status, 405, `${method} ${path}`);
    assertNoCORS(response, `${method} ${path}`);
  }
  assert.equal((await request(baseURL, `${scope}/entries`, { method: "OPTIONS" })).status, 405);

  for (const path of ["/spaces/fixtures", "/spaces/fixtures/webhook_definitions", "/__foliolet/reset"]) {
    assertNoCORS(await preflight(baseURL, path, "GET", ["authorization"]), path);
  }
  const management = await request(baseURL, `${scope}/entries/intro`, {
    headers: { origin, accept: "application/vnd.contentful.management.v1+json" },
  });
  assert.equal(management.status, 200);
  assertNoCORS(management, "management read");
});
