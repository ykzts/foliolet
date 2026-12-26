import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/editorial/", import.meta.url));
const link = (linkType, id) => ({ sys: { type: "Link", linkType, id } });
const localized = (values) => Object.fromEntries(
  Object.entries(values).map(([id, value]) => [id, { "en-US": value }]),
);

function rejection(name, expected) {
  return (error) => {
    assert.equal(error.name, name);
    const { status, message, details } = JSON.parse(error.message);
    assert.equal(status, 422);
    assert.equal(message, "Validation error");
    assert.deepEqual(details.errors.map((item) => [item.name, item.path]), expected);
    return true;
  };
}

async function startSeed(t, seed) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-validation-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  await writeFile(join(directory, "seed.json"), JSON.stringify({
    version: 1, space: "fixtures", environment: "main", locales: [{ code: "en-US", default: true }], ...seed,
  }));
  return startFoliolet(t, { seedDirectory: directory });
}

test("rejected entry writes leave versions, snapshots and Webhooks unchanged", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { management, delivery } = createClients(baseURL, { space: "editorial" });
  const params = { entryId: "river-walk" };
  const before = await management.entry.get(params);
  const published = await delivery.withAllLocales.getEntry("river-walk");
  const update = (fields) => management.entry.update(params, {
    ...before, fields: { ...before.fields, ...localized(fields) },
  });

  for (const [fields, name, errors] of [
    [{ subtitle: "Undeclared" }, "UnknownField", [["unknown", ["fields", "subtitle"]]]],
    [{ title: 1 }, "InvalidEntry", [["type", ["fields", "title", "en-US"]]]],
    [{ title: "a".repeat(257) }, "InvalidEntry", [["size", ["fields", "title", "en-US"]]]],
    [{ author: link("Asset", "river") }, "InvalidEntry", [["in", ["fields", "author", "en-US", "sys", "linkType"]]]],
    [{ author: "writer", image: { sys: { type: "Link", linkType: "Asset" } } }, "InvalidEntry", [
      ["type", ["fields", "author", "en-US"]], ["required", ["fields", "image", "en-US", "sys", "id"]],
    ]],
  ]) {
    await assert.rejects(update(fields), rejection(name, errors));
    await assert.rejects(management.entry.createWithId(
      { entryId: "rejected", contentTypeId: "article" }, { fields: localized(fields) },
    ), rejection(name, errors));
  }
  assert.deepEqual(await management.entry.get(params), before);
  assert.deepEqual(await delivery.withAllLocales.getEntry("river-walk"), published);
  await assert.rejects(management.entry.get({ entryId: "rejected" }), { name: "NotFound" });

  // Event IDs end with a sequence number, so this one shows that the rejected
  // writes did not queue any Webhook events.
  const response = await request(baseURL, "/spaces/editorial/environments/main/entries/river-walk", {
    method: "PUT",
    headers: {
      Accept: "application/vnd.contentful.management.v1+json",
      "X-Contentful-Version": String(before.sys.version),
    },
    body: JSON.stringify({ fields: { ...before.fields, ...localized({ title: "Valid", author: link("Entry", "absent") }) } }),
  });
  assert.equal(response.status, 200);
  assert.match(response.headers.get("x-foliolet-event"), /-1$/);

  const edited = await response.json();
  assert.equal(edited.sys.version, before.sys.version + 1);
  await management.entry.publish(params, edited);
  const { fields } = await delivery.withoutLinkResolution.getEntry("river-walk");
  assert.equal(fields.title, "Valid");
  assert.deepEqual(fields.author, link("Entry", "absent"));
});

test("drafts can be incomplete but array elements must match their items", async (t) => {
  const { baseURL } = await startSeed(t, {
    contentTypes: [{
      id: "article",
      fields: [
        { id: "title", type: "Symbol", required: true },
        { id: "tags", type: "Array", items: { type: "Symbol" } },
        { id: "gallery", type: "Array", items: { type: "Link", linkType: "Asset" } },
      ],
    }],
  });
  const { management } = createClients(baseURL);
  const params = { entryId: "draft" };
  const create = (fields) => management.entry.createWithId(
    { ...params, contentTypeId: "article" }, { fields: localized(fields) },
  );
  await assert.rejects(create({ tags: ["a", 1], gallery: [link("Asset", "a"), link("Entry", "b"), null] }),
    rejection("InvalidEntry", [
      ["type", ["fields", "tags", "en-US", 1]],
      ["in", ["fields", "gallery", "en-US", 1, "sys", "linkType"]],
      ["type", ["fields", "gallery", "en-US", 2]],
    ]));

  const draft = await create({ title: null, tags: ["a"], gallery: [link("Asset", "a")] });
  await assert.rejects(management.entry.publish(params, draft),
    rejection("ValidationFailed", [["required", ["fields", "title", "en-US"]]]));
  assert.deepEqual(await management.entry.get(params), draft);
  draft.fields.title["en-US"] = "Complete";
  const published = await management.entry.publish(params, await management.entry.update(params, draft));
  assert.deepEqual(published.fields, draft.fields);
});

test("publication checks seeded values, and minimal content types stay unchecked", async (t) => {
  const { baseURL } = await startSeed(t, {
    contentTypes: [
      { id: "minimal" },
      { id: "article", fields: [{ id: "title", type: "Symbol", required: true }, { id: "rank", type: "Integer" }] },
    ],
    entries: [
      { id: "mismatched", contentType: "article", status: "published", fields: localized({ rank: "1", extra: true }) },
    ],
  });
  const { management, delivery } = createClients(baseURL);
  const params = { entryId: "mismatched" };
  const seeded = await management.entry.get(params);
  assert.equal((await delivery.getEntry("mismatched")).fields.rank, "1");
  await assert.rejects(management.entry.publish(params, seeded), rejection("ValidationFailed", [
    ["unknown", ["fields", "extra"]],
    ["type", ["fields", "rank", "en-US"]],
    ["required", ["fields", "title", "en-US"]],
  ]));
  assert.deepEqual(await management.entry.get(params), seeded);

  const minimal = await management.entry.create({ contentTypeId: "minimal" }, { fields: localized({ anything: [1, "a"] }) });
  const published = await management.entry.publish({ entryId: minimal.sys.id }, minimal);
  assert.deepEqual(published.fields, minimal.fields);
});
