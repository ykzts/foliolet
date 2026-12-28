import assert from "node:assert/strict";
import { mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";
import { request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const entries = `${scope}/entries`;
const management = { Accept: "application/vnd.contentful.management.v1+json" };
const at = (fraction) => `2026-01-01T00:00:00.${fraction}Z`;

async function read(baseURL, path, options) {
  const response = await request(baseURL, path, options);
  const text = await response.text();
  assert.equal(response.status, 200, `${path}: ${text}`);
  return JSON.parse(text);
}

test("sys timestamps expose UTC milliseconds across APIs and when querying a reopened database", async (t) => {
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-timestamps-"));
  t.after(() => rm(seedDirectory, { recursive: true, force: true }));
  await mkdir(join(seedDirectory, "entries"));
  const databaseFile = join(seedDirectory, "state.db");
  const date = "2026-01-01T01:00:00.500987+01:00";
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space: "fixtures", environment: "main", locales: [{ code: "en-US", default: true }],
    contentTypes: [{ id: "article", name: "Article", fields: [{ id: "when", name: "When", type: "Date" }] }],
  }));
  for (const [id, createdAt, updatedAt] of [
    ["zero", "2026-01-01T00:00:00Z", at("500")],
    ["alpha", "2026-01-01T01:00:00.520999+01:00", at("520999")],
    ["bravo", at("520"), at("520")],
  ]) {
    await writeFile(join(seedDirectory, "entries", `${id}.json`), JSON.stringify({
      id, contentType: "article", status: "published",
      fields: { when: { "en-US": date } },
      sys: { createdAt, updatedAt, firstPublishedAt: createdAt, publishedAt: updatedAt },
    }));
  }

  const seeded = await startFoliolet(t, { seedDirectory, databaseFile, preview: true });
  for (const [id, createdAt, updatedAt] of [["zero", at("000"), at("500")], ["alpha", at("520"), at("520")]]) {
    const { sys, fields } = await read(seeded.baseURL, `${entries}/${id}`);
    assert.equal(sys.createdAt, createdAt);
    assert.equal(sys.updatedAt, updatedAt);
    assert.equal(fields.when, date);
  }
  await seeded.stop();

  // Previous releases stored variable-length fractions and full seconds.
  const database = new DatabaseSync(databaseFile);
  const legacy = database.prepare(
    "UPDATE resources SET created_at = ?, updated_at = ?, first_published_at = ?, published_at = ? WHERE id = ?",
  );
  legacy.run("2026-01-01T00:00:00Z", at("5"), "2026-01-01T00:00:00Z", at("5"), "zero");
  legacy.run(at("52"), at("52"), at("52"), at("52"), "bravo");
  database.close();

  const { baseURL, previewURL } = await startFoliolet(t, { databaseFile, withoutSeed: true, preview: true });
  for (const url of [baseURL, previewURL]) {
    async function ids(query) {
      const page = await read(url, `${entries}?${new URLSearchParams(query)}`);
      return page.items.map(({ sys }) => sys.id);
    }
    for (const field of ["createdAt", "updatedAt"]) {
      assert.deepEqual(await ids({ order: `sys.${field}` }), ["zero", "alpha", "bravo"]);
      assert.deepEqual(await ids({ order: `-sys.${field},-sys.id` }), ["bravo", "alpha", "zero"]);
      assert.deepEqual(await ids({ [`sys.${field}`]: at("520"), order: "sys.id" }), ["alpha", "bravo"]);
      assert.deepEqual(await ids({ [`sys.${field}[lt]`]: at("520") }), ["zero"]);
      assert.deepEqual(await ids({ [`sys.${field}[gt]`]: at("520") }), []);
    }
    assert.deepEqual(await ids({
      content_type: "article", "fields.when": date, order: "sys.id",
    }), ["alpha", "bravo", "zero"]);
    assert.deepEqual(await ids({ content_type: "article", "fields.when": at("500") }), []);
  }

  const draft = await read(baseURL, `${entries}/zero`, { headers: management });
  for (const [field, expected] of Object.entries({
    createdAt: at("000"), updatedAt: at("500"), firstPublishedAt: at("000"), publishedAt: at("500"),
  })) {
    assert.equal(draft.sys[field], expected);
  }
  assert.equal(draft.fields.when["en-US"], date);
  const sync = await read(baseURL, `${scope}/sync?initial=true`);
  const zero = sync.items.find(({ sys }) => sys.id === "zero");
  assert.equal(zero.sys.createdAt, at("000"));
  assert.equal(zero.sys.updatedAt, at("500"));

  const graphql = await read(baseURL, "/content/v1/spaces/fixtures/environments/main", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query: '{ article(id: "zero") { sys { firstPublishedAt publishedAt } when } }' }),
  });
  assert.deepEqual(graphql, {
    data: { article: { sys: { firstPublishedAt: at("000"), publishedAt: at("500") }, when: date } },
  });

  const unpublished = await request(baseURL, `${entries}/zero/published`, { method: "DELETE", headers: management });
  assert.ok(unpublished.ok, await unpublished.text());
  const token = new URL(sync.nextSyncUrl).searchParams.get("sync_token");
  const delta = await read(baseURL, `${scope}/sync?sync_token=${token}`);
  const [deleted] = delta.items;
  assert.equal(deleted.sys.type, "DeletedEntry");
  assert.equal(deleted.sys.createdAt, at("000"));
  assert.match(deleted.sys.deletedAt, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/);
  assert.equal(deleted.sys.updatedAt, deleted.sys.deletedAt);
});
