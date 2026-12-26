import assert from "node:assert/strict";
import { request as send } from "node:http";
import test from "node:test";
import { createClients, startFoliolet } from "./harness.mjs";

const accept = "application/vnd.contentful.management.v1+json";

test("web pages on other sites cannot use the Management API", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const { management } = createClients(baseURL);
  const definition = { name: "page", url: "http://127.0.0.1:9/", topics: ["*.*"] };

  // fetch does not let callers set Host, so use the lower-level client.
  const call = (method, path, headers, body) => new Promise((resolve, reject) => {
    const outgoing = send(new URL(path, baseURL), { method, headers: { accept, ...headers } }, (response) => {
      response.resume();
      response.once("end", () => resolve(response.statusCode));
    });
    outgoing.once("error", reject);
    outgoing.end(body && JSON.stringify(body));
  });
  const path = "/spaces/fixtures/webhook_definitions";
  const page = { origin: "https://attacker.example", "content-type": "text/plain" };

  assert.equal(await call("POST", path, page, definition), 403);
  assert.equal(await call("GET", path, { host: `attacker.example:${baseURL.port}` }), 403);
  assert.equal((await management.webhook.getMany({})).total, 0);

  await management.webhook.create({}, { ...definition, name: "sdk" });
  assert.equal((await management.webhook.getMany({})).total, 1);
});
