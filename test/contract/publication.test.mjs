import assert from "node:assert/strict";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/populated/", import.meta.url));
const path = "/spaces/fixtures/environments/main/entries/missing";
const headers = { Accept: "application/vnd.contentful.management.v1+json" };
const fields = (title) => ({ title: { "en-US": title, "en-GB": title, "fr-CA": title } });

function sdkError(name, status) {
  return (error) => {
    assert.equal(error.name, name);
    assert.equal(JSON.parse(error.message).status, status);
    return true;
  };
}

test("publication changes the individual, collection and linked Delivery views together", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { management, delivery } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");

  async function checkDelivery(title, revision, version, createdAt, updatedAt) {
    const collection = await delivery.getEntries({ "sys.id": "missing" });
    const intro = await delivery.withoutUnresolvableLinks.getEntry("intro");
    const direct = await request(baseURL, path);
    if (title === undefined) {
      assert.equal(direct.status, 404);
      await assert.rejects(delivery.getEntry("missing"), { message: "The resource could not be found." });
      assert.deepEqual(collection.items, []);
      assert.equal(collection.total, 0);
      assert.deepEqual(intro.fields.related, []);
      return;
    }

    assert.equal(direct.status, 200);
    const entry = await delivery.getEntry("missing");
    assert.deepEqual(await direct.json(), entry);
    assert.deepEqual(collection.items, [entry]);
    assert.equal(collection.total, 1);
    assert.deepEqual(intro.fields.related, [entry]);
    assert.equal(entry.fields.title, title);
    assert.equal(entry.sys.revision, revision);
    assert.equal(entry.sys.publishedVersion, version);
    assert.equal(entry.sys.createdAt, createdAt);
    assert.equal(entry.sys.updatedAt, updatedAt);
  }

  let draft = await environment.createEntryWithId("article", "missing", {
    fields: { title: { "en-US": "A", "en-GB": "" } },
  });
  await checkDelivery();
  await assert.rejects(draft.publish(), (error) => {
    sdkError("ValidationFailed", 422)(error);
    assert.deepEqual(JSON.parse(error.message).details.errors.map((item) => [item.name, item.path]), [
      ["required", ["fields", "title", "en-GB"]],
      ["required", ["fields", "title", "fr-CA"]],
    ]);
    return true;
  });
  assert.deepEqual((await environment.getEntry("missing")).toPlainObject(), draft.toPlainObject());
  await checkDelivery();

  draft.fields = fields("A");
  draft = await draft.update();
  const a = await draft.publish();
  const first = a.sys.firstPublishedAt;
  assert.equal(a.sys.version, draft.sys.version + 1);
  assert.equal(a.sys.publishedVersion, draft.sys.version);
  assert.equal(a.sys.publishedCounter, 1);
  assert.equal(first, a.sys.publishedAt);
  await checkDelivery("A", 1, a.sys.publishedVersion, first, a.sys.publishedAt);

  const edit = await environment.getEntry("missing");
  edit.fields = fields("B");
  const bDraft = await edit.update();
  assert.equal(bDraft.sys.version, a.sys.version + 1);
  assert.equal(bDraft.sys.publishedCounter, 1);
  assert.equal(bDraft.sys.publishedAt, a.sys.publishedAt);
  await assert.rejects(a.publish(), sdkError("VersionMismatch", 409));
  await checkDelivery("A", 1, a.sys.publishedVersion, first, a.sys.publishedAt);

  const b = await bDraft.publish();
  assert.equal(b.sys.version, bDraft.sys.version + 1);
  assert.equal(b.sys.publishedVersion, bDraft.sys.version);
  assert.equal(b.sys.publishedCounter, 2);
  assert.equal(b.sys.firstPublishedAt, first);
  assert.ok(Date.parse(b.sys.publishedAt) >= Date.parse(a.sys.publishedAt));
  await checkDelivery("B", 2, b.sys.publishedVersion, first, b.sys.publishedAt);

  const stale = await request(baseURL, `${path}/published`, {
    method: "DELETE", headers: { ...headers, "X-Contentful-Version": String(bDraft.sys.version) },
  });
  assert.equal(stale.status, 409);
  assert.deepEqual((await stale.json()).details, { expected: b.sys.version, provided: bDraft.sys.version });
  await checkDelivery("B", 2, b.sys.publishedVersion, first, b.sys.publishedAt);

  const unpublished = await b.unpublish();
  assert.deepEqual(unpublished.fields, fields("B"));
  assert.equal(unpublished.sys.version, b.sys.version + 1);
  assert.equal(unpublished.sys.publishedVersion, undefined);
  assert.equal(unpublished.sys.publishedAt, undefined);
  assert.equal(unpublished.sys.publishedCounter, 2);
  assert.equal(unpublished.sys.firstPublishedAt, first);
  await assert.rejects(unpublished.unpublish(), sdkError("NotFound", 404));
  await checkDelivery();

  const republished = await unpublished.publish();
  assert.equal(republished.sys.version, unpublished.sys.version + 1);
  assert.equal(republished.sys.publishedVersion, unpublished.sys.version);
  assert.equal(republished.sys.publishedCounter, 3);
  assert.equal(republished.sys.firstPublishedAt, first);
  await checkDelivery("B", 3, republished.sys.publishedVersion, first, republished.sys.publishedAt);
});
