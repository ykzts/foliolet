import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createClients, startFoliolet } from "./harness.mjs";

const params = { contentTypeId: "article" };
const field = (id, type, defaultValue, properties) => ({
  id, name: id, type, localized: false, required: false, defaultValue, ...properties,
});
const contentType = {
  id: "article", name: "Article", displayField: "title",
  fields: [
    field("title", "Symbol", { "en-US": "Untitled", de: "Ohne Titel" }, { localized: true, required: true }),
    field("body", "Text", { "en-US": "Empty", de: null }, { localized: true }),
    field("rank", "Integer", { "en-US": 1 }, { validations: [{ range: { max: 5 } }] }),
    field("featured", "Boolean", { "en-US": false }),
    field("tags", "Array", { "en-US": ["go"] }, { items: { type: "Symbol" } }),
  ],
};
const defaults = Object.fromEntries(contentType.fields.map(({ id, defaultValue }) => [id, defaultValue]));

/** Starts with a content type whose seeded entry lacks every field with a default. */
async function startWithDefaults(t) {
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-defaults-"));
  t.after(() => rm(seedDirectory, { recursive: true, force: true }));
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space: "fixtures", environment: "main",
    locales: [{ code: "en-US", default: true }, { code: "de", fallback: "en-US", optional: true }],
    contentTypes: [contentType],
    entries: [{ id: "seeded", contentType: "article", status: "published", fields: {} }],
  }));
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  return createClients(baseURL);
}

test("entries with both ID modes get the default values and can be published", async (t) => {
  const { management: { entry }, delivery } = await startWithDefaults(t);
  const generated = await entry.create(params, { fields: {} });
  assert.deepEqual(generated.fields, defaults);
  const created = await entry.createWithId({ ...params, entryId: "supplied" }, { fields: {} });
  assert.deepEqual(created.fields, defaults);
  assert.equal(created.sys.version, 1);
  assert.deepEqual(await entry.get({ entryId: "supplied" }), created);

  await entry.publish({ entryId: "supplied" }, created);
  const expected = { title: "Untitled", body: "Empty", rank: 1, featured: false, tags: ["go"] };
  assert.deepEqual((await delivery.getEntry("supplied")).fields, expected);
  // A null default stops the fallback to the default locale.
  assert.deepEqual((await delivery.getEntry("supplied", { locale: "de" })).fields, {
    ...expected, title: "Ohne Titel", body: null,
  });

  assert.deepEqual((await entry.get({ entryId: "seeded" })).fields, {});
  assert.deepEqual((await delivery.getEntry("seeded")).fields, {});
});

test("supplied fields get no default values, and neither do updates", async (t) => {
  const { management: { entry } } = await startWithDefaults(t);
  const supplied = { title: { "en-US": "Hello" }, body: { de: "Text" }, rank: { "en-US": null }, tags: {} };
  const created = await entry.createWithId({ ...params, entryId: "intro" }, { fields: supplied });
  assert.deepEqual(created.fields, { ...supplied, featured: { "en-US": false } });

  const fields = { title: { "en-US": "Edited" } };
  const updated = await entry.update({ entryId: "intro" }, { ...created, fields });
  assert.deepEqual(updated.fields, fields);
});

test("activated default values apply to later entries, and invalid ones prevent publication", async (t) => {
  const { management } = await startWithDefaults(t);
  const { entry } = management;
  const create = (entryId) => entry.createWithId({ ...params, entryId }, { fields: {} });
  const first = await create("first");

  const model = await management.contentType.get(params);
  const fields = model.fields.map((item) => (item.id === "rank" ? { ...item, defaultValue: { "en-US": 9 } } : item));
  const draft = await management.contentType.update(params, { ...model, fields });
  assert.deepEqual((await create("second")).fields, defaults);
  await management.contentType.publish(params, draft);

  const third = await create("third");
  assert.deepEqual(third.fields, { ...defaults, rank: { "en-US": 9 } });
  await assert.rejects(entry.publish({ entryId: "third" }, third), (error) => {
    assert.equal(error.name, "ValidationFailed");
    assert.deepEqual(JSON.parse(error.message).details.errors.map(({ name, path }) => [name, path]), [
      ["range", ["fields", "rank", "en-US"]],
    ]);
    return true;
  });
  assert.deepEqual(await entry.get({ entryId: "first" }), first);
});
