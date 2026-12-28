import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { createClients, request, startFoliolet } from "./harness.mjs";

const fixture = (name) => fileURLToPath(new URL(`../../testdata/seeds/${name}/`, import.meta.url));
const fields = (title) => ({ title: { "en-US": title } });
const cmaHeaders = { Accept: "application/vnd.contentful.management.v1+json" };
const prefix = "/spaces/fixtures/environments/main";

async function legacyEnvironment(baseURL) {
  const { management } = createClients(baseURL, { managementType: "legacy" });
  const space = await management.getSpace("fixtures");
  assert.equal(space.sys.type, "Space");
  const environment = await space.getEnvironment("main");
  assert.equal(environment.sys.type, "Environment");
  return environment;
}

function errorStatus(status, id) {
  return (error) => {
    const body = JSON.parse(error.message);
    assert.equal(body.status, status);
    assert.equal(error.name, id);
    return true;
  };
}

test("management SDK looks up the catalog and creates entries with both ID modes", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const environment = await legacyEnvironment(baseURL);
  const article = await environment.getContentType("article");
  assert.equal(article.sys.id, "article");
  assert.equal(article.displayField, "title");
  assert.ok(article.fields.some((field) => field.id === "title"));

  const generated = await environment.createEntry("article", { fields: fields("Generated") });
  assert.match(generated.sys.id, /^[A-Za-z0-9_.-]+$/);
  assert.equal(generated.sys.version, 1);
  assert.equal(generated.sys.contentType.sys.id, "article");
  const provided = await environment.createEntryWithId("article", "provided", {
    fields: { title: { "en-US": "Color", "en-GB": "Colour" } },
  });
  assert.equal(provided.sys.id, "provided");
  assert.equal(provided.sys.version, 1);
  assert.deepEqual(provided.metadata, { tags: [], concepts: [] });

  const raw = await request(baseURL, `${prefix}/entries/provided`, { headers: cmaHeaders });
  assert.equal(raw.status, 200);
  assert.deepEqual(await raw.json(), provided.toPlainObject());
  const entries = await environment.getEntries();
  assert.ok(entries.items.some((entry) => entry.sys.id === "draft"));
  assert.ok(entries.items.every((entry) => Array.isArray(entry.metadata.tags) && Array.isArray(entry.metadata.concepts)));
  assert.deepEqual((await environment.getEntry("provided")).fields, provided.fields);

  await assert.rejects(environment.createEntryWithId("article", "provided", {
    fields: fields("Duplicate"),
  }), errorStatus(409, "VersionMismatch"));
  await assert.rejects(environment.createEntry("missing-type", {
    fields: fields("Invalid"),
  }), errorStatus(400, "BadRequest"));
  await assert.rejects(environment.createEntry("article", {
    fields: { title: { "de-DE": "Unknown locale" } },
  }), errorStatus(400, "BadRequest"));
  await assert.rejects(environment.createEntry("article", {
    fields: fields("Tagged"),
    metadata: { tags: [{ sys: { type: "Link", linkType: "Tag", id: "local" } }] },
  }), errorStatus(400, "BadRequest"));
  assert.equal((await environment.getEntries()).total, entries.total);
  assert.deepEqual((await environment.getEntry("provided")).fields, provided.fields);
});

test("management SDK checks versions atomically and preserves the publication", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("unpublished-edits") });
  const environment = await legacyEnvironment(baseURL);
  const { delivery } = createClients(baseURL);
  const [first, second] = await Promise.all([
    environment.getEntry("intro"),
    environment.getEntry("intro"),
  ]);
  assert.equal(first.sys.version, second.sys.version);
  const initialVersion = first.sys.version;
  const publishedVersion = first.sys.publishedVersion;
  first.fields = fields("First writer");
  second.fields = fields("Second writer");
  const outcomes = await Promise.allSettled([first.update(), second.update()]);
  const successful = outcomes.filter((result) => result.status === "fulfilled");
  const rejected = outcomes.filter((result) => result.status === "rejected");
  assert.equal(successful.length, 1);
  assert.equal(rejected.length, 1);
  errorStatus(409, "VersionMismatch")(rejected[0].reason);
  assert.deepEqual(JSON.parse(rejected[0].reason.message).details, {
    expected: initialVersion + 1, provided: initialVersion,
  });

  const saved = await environment.getEntry("intro");
  assert.equal(saved.sys.version, initialVersion + 1);
  assert.equal(saved.sys.publishedVersion, publishedVersion);
  assert.deepEqual(saved.fields, successful[0].value.fields);
  assert.equal((await delivery.getEntry("intro")).fields.title, "Original title");

  await assert.rejects(saved.delete(), errorStatus(409, "Conflict"));
  assert.equal((await environment.getEntry("intro")).sys.version, saved.sys.version);
  assert.equal((await delivery.getEntry("intro")).fields.title, "Original title");
});

test("updates without a version change nothing", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { management } = createClients(baseURL);
  const definition = { name: "Note", fields: [] };
  await management.contentType.createWithId({ contentTypeId: "note" }, definition);
  const file = { url: "//example.invalid/a.png", fileName: "a.png", contentType: "image/png" };
  const asset = { fields: { title: { "en-US": "Changed" }, file: { "en-US": file } } };
  const send = (path, headers, body) => request(baseURL, `${prefix}/${path}`, {
    method: "PUT", headers: { ...cmaHeaders, ...headers }, body: body && JSON.stringify(body),
  });

  for (const { path, body, headers = [{}], get, update } of [
    {
      path: "entries/draft", body: { fields: fields("Changed") },
      headers: [{}, { "X-Contentful-Content-Type": "article" }],
      get: () => management.entry.get({ entryId: "draft" }),
      update: (data) => management.entry.update({ entryId: "draft" }, data),
    },
    {
      path: "assets/intro", body: asset,
      get: () => management.asset.get({ assetId: "intro" }),
      update: (data) => management.asset.update({ assetId: "intro" }, data),
    },
    {
      path: "content_types/note", body: { ...definition, name: "Changed" },
      get: () => management.contentType.get({ contentTypeId: "note" }),
      update: (data) => management.contentType.update({ contentTypeId: "note" }, data),
    },
  ]) {
    const before = await get();
    for (const header of headers) {
      const response = await send(path, header, body);
      const error = await response.json();
      assert.deepEqual([response.status, error.sys.id], [409, "VersionMismatch"], path);
      assert.deepEqual(error.details, { expected: before.sys.version });
      assert.equal(response.headers.get("x-foliolet-event"), null);
    }
    // The SDK sends version 0 if the data has none.
    await assert.rejects(update({ sys: {}, ...body }), errorStatus(409, "VersionMismatch"));
    assert.equal((await send(`${path}-missing`, { "X-Contentful-Version": "0" }, body)).status, 404);
    assert.equal((await send(path, { "X-Contentful-Version": "-1" }, body)).status, 400);

    // Publication without a version is still a malformed request.
    const publication = await send(`${path}/published`, {});
    assert.deepEqual([publication.status, (await publication.json()).sys.id], [400, "BadRequest"], path);
    assert.deepEqual(await get(), before);
  }
});

test("plain management SDK deletes drafts and keeps scopes isolated", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { management, delivery } = createClients(baseURL);
  const unknown = createClients(baseURL, { environment: "other" }).management;
  await assert.rejects(unknown.entry.getMany({}), errorStatus(404, "NotFound"));
  await assert.rejects(unknown.entry.delete({ entryId: "draft" }), errorStatus(404, "NotFound"));
  assert.equal((await management.entry.get({ entryId: "draft" })).sys.id, "draft");
  await management.entry.delete({ entryId: "draft" });
  await assert.rejects(management.entry.get({ entryId: "draft" }), errorStatus(404, "NotFound"));
  assert.deepEqual((await delivery.getEntries()).items.map((entry) => entry.sys.id), ["intro"]);
});
