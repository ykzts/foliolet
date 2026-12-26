import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClient as createDeliveryClient } from "contentful";
import { createClient as createManagementClient } from "contentful-management";
import { request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/editorial/", import.meta.url));
const params = { spaceId: "editorial", environmentId: "main", entryId: "river-walk" };
const originalTitle = "A walk by the river";
const newTitle = "An evening by the river";
const publishTopic = "ContentManagement.Entry.publish";
const unpublishTopic = "ContentManagement.Entry.unpublish";

test("editorial workflow runs twice against the same seed", { timeout: 10000 }, async (t) => {
  let delivery;
  const events = new Map();
  const receiver = createServer(async (req, res) => {
    try {
      const event = req.headers["x-contentful-idempotency-key"];
      const topic = req.headers["x-contentful-topic"];
      let body = "";
      for await (const chunk of req) body += chunk;
      const payload = JSON.parse(body);
      const current = topic === publishTopic ? await delivery.getEntry(params.entryId) : null;
      events.set(event, { topic, payload, title: current?.fields.title });
      res.writeHead(204).end();
    } catch {
      res.writeHead(500).end();
    }
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const { baseURL } = await startFoliolet(t, {
    seedDirectory,
    webhooks: [{
      name: "editorial-preview",
      url: `http://127.0.0.1:${receiver.address().port}`,
      topics: [publishTopic, unpublishTopic],
    }],
  });

  const connection = { host: baseURL.host, insecure: true, proxy: false, timeout: 5000, retryOnError: false };
  delivery = createDeliveryClient({
    ...connection, space: params.spaceId, environment: params.environmentId, accessToken: "local-delivery",
  });
  let committedEvent;
  const management = createManagementClient({
    ...connection,
    accessToken: "local-management",
    responseLogger(response) {
      committedEvent = response.headers?.["x-foliolet-event"];
    },
  }, { type: "plain" });

  async function waitForWebhook(event, topic) {
    assert.ok(event, "the Management response contains a Foliolet event ID");
    const result = await request(baseURL, `/__foliolet/deliveries/${event}?wait_ms=3000`);
    assert.equal(result.status, 200);
    assert.deepEqual(await result.json(), {
      eventId: event, topic, outcome: "success",
      deliveries: [{
        subscription: "editorial-preview", outcome: "success", httpStatus: 204,
        attempts: [{ attempt: 1, outcome: "success", httpStatus: 204 }],
      }],
    });
    return events.get(event);
  }

  for (let run = 0; run < 2; run++) {
    const before = await delivery.getEntry(params.entryId);
    assert.equal(before.fields.title, originalTitle);
    assert.equal(before.fields.author.fields.name, "Sora Ellis");
    assert.equal(before.fields.image.fields.file.fileName, "river.png");

    const draft = await management.entry.get(params);
    assert.equal(draft.sys.version, 2);
    draft.fields.title["en-US"] = newTitle;
    const edited = await management.entry.update(params, draft);
    assert.equal((await delivery.getEntry(params.entryId)).fields.title, originalTitle);

    const published = await management.entry.publish(params, edited);
    const publishEvent = committedEvent;
    const publication = await waitForWebhook(publishEvent, publishTopic);
    assert.equal(publication.payload.fields.title["en-US"], newTitle);
    assert.equal(publication.title, newTitle);

    await management.entry.unpublish(params, published);
    const unpublishEvent = committedEvent;
    const tombstone = await waitForWebhook(unpublishEvent, unpublishTopic);
    assert.equal(tombstone.payload.sys.type, "DeletedEntry");
    assert.equal(tombstone.payload.sys.id, params.entryId);
    assert.deepEqual(Object.keys(tombstone.payload), ["sys"]);
    await assert.rejects(delivery.getEntry(params.entryId), { message: "The resource could not be found." });

    const reset = await request(baseURL, "/__foliolet/reset", {
      method: "POST", headers: { "X-Foliolet-Control": "reset" },
    });
    assert.equal(reset.status, 204);
    assert.equal((await delivery.getEntry(params.entryId)).fields.title, originalTitle);
    assert.equal((await management.entry.get(params)).sys.version, 2);
    for (const event of [publishEvent, unpublishEvent]) {
      assert.equal((await request(baseURL, `/__foliolet/deliveries/${event}`)).status, 404);
    }
  }
  assert.equal(events.size, 4);
});
