import assert from "node:assert/strict";
import { test } from "node:test";
import { assertContractEqual, createClients, request, startFoliolet } from "./harness.mjs";

test("reports readiness and shuts down on SIGTERM", { timeout: 15000 }, async (t) => {
  const { baseURL, stop } = await startFoliolet(t);
  const health = await request(baseURL, "/healthz");
  assert.equal(health.status, 204);
  assert.deepEqual(await stop(), { code: 0, signal: null });
});

test("the raw HTTP client and both SDKs reach the local instance", { timeout: 15000 }, async (t) => {
  const { baseURL } = await startFoliolet(t);
  const space = "not-seeded";
  const { delivery, management } = createClients(baseURL, { space });
  const raw = await request(baseURL, `/spaces/${space}/environments/main/entries`);
  assert.equal(raw.status, 404);
  await raw.text();

  const expectSameStatus = (error) => {
    const sdkError = JSON.parse(error.message);
    assertContractEqual(raw, sdkError, (value) => value.status);
    return true;
  };
  await assert.rejects(delivery.getEntries(), expectSameStatus);
  await assert.rejects(management.entry.getMany({}), expectSameStatus);
});
