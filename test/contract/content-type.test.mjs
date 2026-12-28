import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClient as createDeliveryClient } from "contentful";
import { createClients, request, startFoliolet } from "./harness.mjs";

const fixture = (name) => fileURLToPath(new URL(`../../testdata/seeds/${name}/`, import.meta.url));
const prefix = "/spaces/fixtures/environments/main";
const mediaType = "application/vnd.contentful.management.v1+json";
const symbol = (id, properties) => ({ id, name: id, type: "Symbol", localized: false, required: false, ...properties });
const localized = (fields) => Object.fromEntries(
  Object.entries(fields).map(([id, value]) => [id, { "en-US": value }]),
);

function rejection(status, id, check = () => {}) {
  return (error) => {
    const body = JSON.parse(error.message);
    assert.equal(body.status, status);
    assert.equal(error.name, id);
    check(body);
    return true;
  };
}

async function query(baseURL, text) {
  const response = await request(baseURL, "/content/v1/spaces/fixtures", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ query: text }),
  });
  assert.equal(response.status, 200);
  return response.json();
}

async function publishEntry({ entry }, contentTypeId, entryId, fields) {
  const created = await entry.createWithId({ contentTypeId, entryId }, { fields: localized(fields) });
  return entry.publish({ entryId }, created);
}

test("an activated content type serves entries through Delivery, Preview, and GraphQL", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { preview: true });
  const { management, delivery } = createClients(baseURL);
  const { contentType, entry } = management;
  const rootFields = async () => (await query(baseURL, "{ __type(name: \"Query\") { fields { name } } }"))
    .data.__type.fields.map((field) => field.name);
  assert.deepEqual(await rootFields(), ["asset", "assetCollection"]);

  const definition = {
    name: "Article", description: "A page", displayField: "title",
    fields: [symbol("title", { required: true }), { id: "rank", name: "Rank", type: "Integer" }],
  };
  const draft = await contentType.createWithId({ contentTypeId: "article" }, definition);
  assert.equal(draft.sys.version, 1);
  assert.equal(draft.sys.publishedVersion, undefined);
  assert.equal(draft.name, "Article");
  assert.deepEqual(draft.fields.map((field) => field.id), ["title", "rank"]);

  // A draft does not apply to entries yet.
  await assert.rejects(entry.create({ contentTypeId: "article" }, { fields: {} }), rejection(400, "BadRequest"));
  await assert.rejects(delivery.getEntries({ content_type: "article" }));
  assert.deepEqual(await rootFields(), ["asset", "assetCollection"]);

  const activated = await contentType.publish({ contentTypeId: "article" }, draft);
  assert.equal(activated.sys.version, 2);
  assert.equal(activated.sys.publishedVersion, 1);
  assert.equal(activated.sys.publishedCounter, 1);
  assert.deepEqual(await contentType.get({ contentTypeId: "article" }), activated);
  assert.deepEqual(await rootFields(), ["asset", "assetCollection", "article", "articleCollection"]);

  await assert.rejects(
    entry.create({ contentTypeId: "article" }, { fields: localized({ rank: "first" }) }), rejection(422, "InvalidEntry"),
  );
  await publishEntry(management, "article", "intro", { title: "Hello", rank: 1 });
  assert.deepEqual((await delivery.getEntry("intro")).fields, { title: "Hello", rank: 1 });
  assert.equal((await delivery.getEntries({ content_type: "article", "fields.rank[gte]": 1 })).total, 1);
  const preview = createDeliveryClient({
    space: "fixtures", environment: "main", accessToken: "local", host: previewURL.host, insecure: true, proxy: false,
  });
  assert.deepEqual((await preview.getEntry("intro")).fields, { title: "Hello", rank: 1 });
  for (const url of [baseURL, previewURL]) {
    assert.deepEqual(await query(url, "{ article(id: \"intro\") { title rank } }"), {
      data: { article: { title: "Hello", rank: 1 } },
    });
  }

  // An update has no effect before the next activation.
  const updated = await contentType.update({ contentTypeId: "article" }, {
    ...activated, fields: [...activated.fields, symbol("summary", { required: true })],
  });
  assert.equal(updated.sys.version, 3);
  assert.equal(updated.sys.publishedVersion, 1);
  const withSummary = localized({ title: "Second", summary: "Short" });
  await assert.rejects(entry.create({ contentTypeId: "article" }, { fields: withSummary }), rejection(422, "UnknownField"));
  assert.match((await query(baseURL, "{ article(id: \"intro\") { summary } }")).errors[0].message, /summary/);
  const again = await contentType.publish({ contentTypeId: "article" }, updated);
  assert.equal(again.sys.publishedCounter, 2);
  assert.equal(again.sys.firstPublishedAt, activated.sys.firstPublishedAt);
  await entry.create({ contentTypeId: "article" }, { fields: withSummary });
  assert.deepEqual((await query(baseURL, "{ article(id: \"intro\") { title summary } }")).data.article, {
    title: "Hello", summary: null,
  });
  await assert.rejects(
    entry.publish({ entryId: "intro" }, await entry.get({ entryId: "intro" })), rejection(422, "ValidationFailed"),
  );
});

test("content types are listed with their drafts, and versions are checked", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: fixture("populated") });
  const { contentType } = createClients(baseURL).management;
  const seeded = await contentType.getMany({});
  assert.ok(seeded.items.every(({ sys }) => sys.version === 2 && sys.publishedVersion === 1));
  assert.ok(seeded.items.some(({ sys }) => sys.id === "article"));

  const generated = await contentType.create({}, { name: "Generated", fields: [symbol("title")] });
  assert.match(generated.sys.id, /^[A-Za-z][A-Za-z0-9]+$/);
  await contentType.publish({ contentTypeId: generated.sys.id }, generated);
  assert.equal((await query(baseURL, `{ ${generated.sys.id}Collection { total } }`)).errors, undefined);

  const note = await contentType.createWithId({ contentTypeId: "note" }, { name: "Note", fields: [] });
  const page = await contentType.getMany({ query: { skip: seeded.total, limit: 1 } });
  assert.deepEqual([page.total, page.skip, page.limit], [seeded.total + 2, seeded.total, 1]);
  assert.equal(page.items[0].sys.id, generated.sys.id);
  await assert.rejects(contentType.getMany({ query: { order: "name" } }), rejection(400, "BadRequest"));

  await assert.rejects(
    contentType.createWithId({ contentTypeId: "note" }, { name: "Duplicate", fields: [] }),
    rejection(409, "VersionMismatch"),
  );
  const outcomes = await Promise.allSettled(["First", "Second"].map(
    (name) => contentType.update({ contentTypeId: "note" }, { ...note, name }),
  ));
  assert.deepEqual(outcomes.map(({ status }) => status).sort(), ["fulfilled", "rejected"]);
  const { reason } = outcomes.find(({ status }) => status === "rejected");
  const stale = rejection(409, "VersionMismatch", ({ details }) => {
    assert.deepEqual(details, { expected: 2, provided: 1 });
  });
  stale(reason);
  await assert.rejects(contentType.publish({ contentTypeId: "note" }, note), stale);
  for (const path of ["note", "note/published"]) {
    const response = await request(baseURL, `${prefix}/content_types/${path}`, {
      method: "DELETE", headers: { Accept: mediaType, "X-Contentful-Version": "1" },
    });
    assert.equal(response.status, 409);
  }
  const withoutVersion = await request(baseURL, `${prefix}/content_types/note/published`, {
    method: "PUT", headers: { Accept: mediaType },
  });
  assert.equal(withoutVersion.status, 400);
  assert.equal((await contentType.get({ contentTypeId: "note" })).sys.version, 2);
  await assert.rejects(contentType.get({ contentTypeId: "missing" }), rejection(404, "NotFound"));
  await assert.rejects(contentType.delete({ contentTypeId: "missing" }), rejection(404, "NotFound"));
});

test("activated content types are listed without the changes of their drafts", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const { contentType } = createClients(baseURL).management;
  const list = async (query = "") => {
    const response = await request(baseURL, `${prefix}/public/content_types${query}`, { headers: { Accept: mediaType } });
    return { status: response.status, body: await response.json() };
  };
  const activated = async (query) => {
    const { status, body } = await list(query);
    assert.equal(status, 200);
    return body;
  };
  const activate = async (contentTypeId) => contentType.publish(
    { contentTypeId },
    await contentType.createWithId({ contentTypeId }, {
      name: contentTypeId, description: "First", displayField: "title", fields: [symbol("title")],
    }),
  );
  assert.deepEqual(await activated(), { sys: { type: "Array" }, total: 0, skip: 0, limit: 100, items: [] });

  const article = await activate("article");
  await contentType.createWithId({ contentTypeId: "draft" }, { name: "Draft", fields: [] });
  const note = await activate("note");
  const initial = await activated();
  assert.deepEqual([initial.total, initial.skip, initial.limit], [2, 0, 100]);
  assert.deepEqual(initial.items.map(({ sys }) => sys.id), ["article", "note"]);
  const { sys, ...definition } = article;
  assert.deepEqual(initial.items[0], {
    ...definition,
    sys: {
      type: "ContentType", id: "article", space: sys.space, environment: sys.environment,
      revision: 1, createdAt: sys.firstPublishedAt, updatedAt: sys.publishedAt,
    },
  });

  const updated = await contentType.update({ contentTypeId: "article" }, {
    ...article, name: "Changed", description: "Second", displayField: "summary",
    fields: [symbol("title", { omitted: true }), symbol("summary")],
  });
  assert.deepEqual(await activated(), initial);
  const again = await contentType.publish({ contentTypeId: "article" }, updated);
  const [changed] = (await activated()).items;
  assert.equal(changed.name, "Changed");
  assert.deepEqual(changed.fields, again.fields);
  assert.equal(changed.sys.revision, 2);
  assert.equal(changed.sys.createdAt, sys.firstPublishedAt);
  assert.equal(changed.sys.updatedAt, again.sys.publishedAt);

  // Pages and totals do not count the draft.
  const page = await activated("?skip=1&limit=1");
  assert.deepEqual([page.total, page.skip, page.limit], [2, 1, 1]);
  assert.deepEqual(page.items, [initial.items[1]]);
  assert.deepEqual((await activated("?skip=2")).items, []);
  assert.deepEqual((await activated("?limit=0")).items, []);
  for (const query of ["?limit=1001", "?skip=-1", "?order=name"]) {
    const { status, body } = await list(query);
    assert.deepEqual([status, body.sys.id], [400, "BadRequest"], query);
  }

  await contentType.unpublish({ contentTypeId: note.sys.id });
  assert.deepEqual((await activated()).items, [changed]);
});

test("invalid definitions leave the content type unchanged", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const { contentType } = createClients(baseURL).management;
  const params = { contentTypeId: "article" };
  const draft = await contentType.createWithId(params, { name: "Article", fields: [symbol("title")] });
  const current = await contentType.publish(params, draft);

  for (const [fields, path] of [
    [[symbol("title"), symbol("title")], ["fields", 1, "id"]],
    [[symbol("title"), { id: "body", name: "Body", type: "String" }], ["fields", 1, "type"]],
    [[symbol("title", { validations: [{ size: { minimum: 1 } }] })], ["fields", 0, "validations"]],
    [[symbol("title", { type: "Text" })], ["fields", 0, "type"]],
    [[], ["fields"]],
    [[symbol("title", { omitted: true, deleted: true })], ["fields", 0]],
    [[symbol("title", { newId: "1st" })], ["fields", 0, "newId"]],
    [[symbol("title", { newId: "body" }), symbol("body")], ["fields", 0, "newId"]],
  ]) {
    await assert.rejects(
      contentType.update(params, { ...current, fields }),
      rejection(422, "ValidationFailed", ({ details }) => assert.deepEqual(details.errors.map((item) => item.path), [path])),
    );
    await assert.rejects(contentType.createWithId({ contentTypeId: "other" }, {
      name: "Other", displayField: "missing", fields,
    }), rejection(422, "ValidationFailed"));
  }
  await assert.rejects(contentType.update(params, { ...current, metadata: {} }), rejection(400, "BadRequest"));
  assert.deepEqual((await contentType.getMany({})).items, [current]);
});

test("content type writes limit the draft to 50 fields", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const { contentType } = createClients(baseURL).management;
  const params = { contentTypeId: "article" };
  const fields = Array.from({ length: 50 }, (_, i) => symbol(`field${i}`));
  const extra = symbol("extra", { omitted: true });
  const overLimit = { name: "Too many fields", fields: [...fields, extra] };
  const limitError = rejection(422, "ValidationFailed", ({ details }) => {
    assert.deepEqual(details.errors.map(({ path, max }) => [path, max]), [[["fields"], 50]]);
  });
  await assert.rejects(contentType.create({}, overLimit), limitError);
  await assert.rejects(contentType.createWithId(params, overLimit), limitError);
  assert.deepEqual((await contentType.getMany({})).items, []);

  const draft = await contentType.createWithId(params, { name: "Article", fields });
  assert.equal(draft.fields.length, 50);
  await assert.rejects(contentType.update(params, { ...draft, ...overLimit }), limitError);
  assert.deepEqual(await contentType.get(params), draft);

  const updated = await contentType.update(params, {
    ...draft, fields: [{ ...fields[0], deleted: true }, ...fields.slice(1), extra],
  });
  assert.deepEqual(updated.fields.map(({ id }) => id), [...fields.slice(1).map(({ id }) => id), extra.id]);
  assert.equal(updated.fields.at(-1).omitted, true);
});

test("oversized content types from seeds and exports can be edited without growing", async (t) => {
  const params = { contentTypeId: "article" };
  const fields = Array.from({ length: 52 }, (_, i) => symbol(`field${i}`));
  const definition = { name: "Article", fields };
  const locale = { code: "en-US", default: true };
  const sys = { space: { sys: { id: "fixtures" } }, environment: { sys: { id: "main" } } };
  for (const source of ["seed", "export"]) {
    await t.test(source, async (t) => {
      const directory = await mkdtemp(join(tmpdir(), "foliolet-field-limit-"));
      t.after(() => rm(directory, { recursive: true, force: true }));
      const seed = source === "seed";
      const path = join(directory, seed ? "seed.json" : "export.json");
      await writeFile(path, JSON.stringify(seed ? {
        version: 1, space: "fixtures", environment: "main", locales: [locale],
        contentTypes: [{ id: params.contentTypeId, ...definition }],
      } : {
        locales: [{ ...locale, sys }], contentTypes: [{ sys: { ...sys, id: params.contentTypeId }, ...definition }],
      }));
      const { baseURL } = await startFoliolet(t, seed ? { seedDirectory: directory } : { importFile: path });
      const { contentType } = createClients(baseURL).management;

      const current = await contentType.get(params);
      assert.equal(current.fields.length, 52);
      const updated = await contentType.update(params, {
        ...current, name: "Renamed", fields: current.fields.map((field, i) => ({ ...field, omitted: i === 51 })),
      });
      assert.equal(updated.name, "Renamed");
      assert.equal(updated.fields.length, 52);
      const activated = await contentType.publish(params, updated);
      const reduced = await contentType.update(params, { ...activated, fields: activated.fields.slice(0, -1) });
      assert.equal(reduced.fields.length, 51);
      await assert.rejects(
        contentType.update(params, { ...reduced, fields }), rejection(422, "ValidationFailed"),
      );
      assert.deepEqual(await contentType.get(params), reduced);
    });
  }
});

test("a field is omitted, activated, and deleted with its values", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { preview: true });
  const { management, delivery } = createClients(baseURL);
  const { contentType, entry } = management;
  const params = { contentTypeId: "article" };
  let model = await contentType.createWithId(params, { name: "Article", fields: [symbol("title"), symbol("legacy")] });
  model = await contentType.publish(params, model);
  await publishEntry(management, "article", "intro", { title: "Hello", legacy: "Old" });
  const { nextSyncToken } = await delivery.sync({ initial: true });
  const original = await entry.get({ entryId: "intro" });
  const read = async (base, suffix = "") => (await request(base, `${prefix}/entries/intro${suffix}`)).json();

  const omit = (item) => (item.id === "legacy" ? { ...item, omitted: true } : item);
  model = await contentType.update(params, { ...model, fields: model.fields.map(omit) });
  assert.equal((await read(baseURL)).fields.legacy, "Old");
  // The deletion depends on the activated definition and not on the draft.
  await assert.rejects(contentType.update(params, { ...model, fields: [symbol("title")] }), rejection(422, "ValidationFailed"));

  model = await contentType.publish(params, model);
  assert.equal(model.fields[1].omitted, true);
  for (const base of [baseURL, previewURL]) {
    assert.deepEqual((await read(base)).fields, { title: "Hello" });
    assert.deepEqual((await read(base, "?locale=*")).fields, { title: { "en-US": "Hello" } });
    for (const option of ["fields.legacy=Old", "order=fields.legacy", "select=fields.legacy"]) {
      const response = await request(base, `${prefix}/entries?content_type=article&${option}`);
      assert.equal(response.status, 400, option);
    }
    assert.match((await query(base, "{ article(id: \"intro\") { legacy } }")).errors[0].message, /legacy/);
  }
  assert.deepEqual(await entry.get({ entryId: "intro" }), original);
  // Omission can be undone, because the values still exist.
  const restored = await contentType.update(params, { ...model, fields: [symbol("title"), symbol("legacy")] });
  model = await contentType.publish(params, restored);
  assert.equal((await read(baseURL)).fields.legacy, "Old");

  // The convenience method of the SDK leaves the last activation to the caller.
  const legacy = createClients(baseURL, { managementType: "legacy" }).management;
  const environment = await (await legacy.getSpace("fixtures")).getEnvironment("main");
  const deleted = await (await environment.getContentType("article")).omitAndDeleteField("legacy");
  assert.deepEqual(deleted.fields.map((field) => field.id), ["title"]);
  assert.deepEqual(await entry.get({ entryId: "intro" }), original);
  model = await deleted.publish();

  const remaining = await entry.get({ entryId: "intro" });
  assert.deepEqual(remaining, { ...original, fields: localized({ title: "Hello" }) });
  const delta = await delivery.sync({ nextSyncToken });
  assert.deepEqual(delta.entries, []);
  await entry.publish({ entryId: "intro" }, remaining);

  // A new field with the same ID can have another type and starts empty.
  const number = { id: "legacy", name: "Legacy", type: "Integer" };
  model = await contentType.update(params, { ...model.toPlainObject(), fields: [symbol("title"), number] });
  await contentType.publish(params, model);
  assert.deepEqual((await query(baseURL, "{ article(id: \"intro\") { title legacy } }")).data.article, {
    title: "Hello", legacy: null,
  });
});

test("a renamed field keeps its values and gets its new ID on activation", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-renamed-field-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const options = { preview: true, databaseFile: join(directory, "state.db") };
  let { baseURL, previewURL, stop } = await startFoliolet(t, options);
  let { management, delivery } = createClients(baseURL);
  const params = { contentTypeId: "article" };
  const field = (id, properties) => symbol(id, { required: true, ...properties });
  let model = await management.contentType.createWithId(params, {
    name: "Article", displayField: "title", fields: [field("title"), symbol("summary")],
  });
  model = await management.contentType.publish(params, model);
  const published = await publishEntry(management, "article", "intro", { title: "Hello", summary: "Short" });
  const edited = await management.entry.update({ entryId: "intro" }, {
    ...published, fields: localized({ title: "Edited", summary: "Short" }),
  });
  const read = async (base) => (await request(base, `${prefix}/entries/intro`)).json();

  // The draft has the new ID, but nothing else changes before the activation.
  model = await management.contentType.update(params, {
    ...model, fields: [field("title", { newId: "headline" }), symbol("summary")],
  });
  assert.deepEqual(model.fields.map((item) => [item.id, item.newId]), [["headline", undefined], ["summary", undefined]]);
  assert.equal(model.displayField, "headline");
  assert.deepEqual(await management.contentType.get(params), model);
  assert.deepEqual(await management.entry.get({ entryId: "intro" }), edited);
  assert.deepEqual((await read(baseURL)).fields, { title: "Hello", summary: "Short" });
  assert.deepEqual((await query(baseURL, "{ article(id: \"intro\") { title } }")).data.article, { title: "Hello" });
  await assert.rejects(management.contentType.update(params, {
    ...model, fields: [...model.fields, symbol("title")],
  }), rejection(422, "ValidationFailed", ({ details }) => {
    assert.deepEqual(details.errors.map((item) => item.path), [["fields", 2, "id"]]);
  }));

  // The pending change survives a restart.
  await stop();
  ({ baseURL, previewURL, stop } = await startFoliolet(t, options));
  ({ management, delivery } = createClients(baseURL));
  const { nextSyncToken } = await delivery.sync({ initial: true });
  model = await management.contentType.publish(params, model);
  assert.deepEqual(model.fields.map((item) => item.id), ["headline", "summary"]);
  assert.deepEqual((await delivery.sync({ nextSyncToken })).entries, []);
  const renamed = await management.entry.get({ entryId: "intro" });
  assert.deepEqual(renamed, { ...edited, fields: localized({ headline: "Edited", summary: "Short" }) });
  for (const [base, headline, preview] of [[baseURL, "Hello", false], [previewURL, "Edited", true]]) {
    assert.deepEqual((await read(base)).fields, { headline, summary: "Short" });
    const select = (field) => query(base, `{ article(id: "intro", preview: ${preview}) { ${field} } }`);
    assert.deepEqual(await select("headline"), { data: { article: { headline } } });
    assert.match((await select("title")).errors[0].message, /title/);
    const response = await request(base, `${prefix}/entries?content_type=article&fields.title=${headline}`);
    assert.equal(response.status, 400);
  }
  assert.equal((await delivery.getEntries({ content_type: "article", "fields.headline": "Hello" })).total, 1);

  await assert.rejects(management.entry.update({ entryId: "intro" }, edited), rejection(422, "UnknownField"));
  await management.entry.publish({ entryId: "intro" }, renamed);
  assert.equal((await read(baseURL)).fields.headline, "Edited");

  // The previous ID is free again and starts empty.
  model = await management.contentType.update(params, { ...model, fields: [...model.fields, symbol("title")] });
  await management.contentType.publish(params, model);
  assert.deepEqual((await query(baseURL, "{ article(id: \"intro\") { title headline } }")).data.article, {
    title: null, headline: "Edited",
  });
});

test("a disabled field is still served and validated", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { preview: true });
  const { management, delivery } = createClients(baseURL);
  const { contentType, entry } = management;
  const params = { contentTypeId: "article" };
  const note = symbol("note", { disabled: true, required: true });
  let model = await contentType.createWithId(params, { name: "Article", fields: [symbol("title"), note] });
  model = await contentType.publish(params, model);
  assert.equal(model.fields[1].disabled, true);

  const fields = { title: "Hello", note: "Hidden" };
  await publishEntry(management, "article", "intro", fields);
  assert.deepEqual((await delivery.getEntry("intro")).fields, fields);
  for (const base of [baseURL, previewURL]) {
    const response = await request(base, `${prefix}/entries?content_type=article&fields.note=Hidden`);
    assert.deepEqual((await response.json()).items.map((item) => item.fields), [fields]);
    assert.deepEqual(await query(base, "{ article(id: \"intro\") { title note } }"), { data: { article: fields } });
  }

  // The field is hidden from editors only, so an entry still needs its value.
  await assert.rejects(
    publishEntry(management, "article", "empty", { title: "Empty" }),
    rejection(422, "ValidationFailed", ({ details }) => {
      assert.deepEqual(details.errors.map(({ name, path }) => [name, path]), [["required", ["fields", "note", "en-US"]]]);
    }),
  );
  model = await contentType.update(params, { ...model, fields: [symbol("title"), { ...note, required: false }] });
  await contentType.publish(params, model);
  await entry.publish({ entryId: "empty" }, await entry.get({ entryId: "empty" }));
  assert.deepEqual((await delivery.getEntry("empty")).fields, { title: "Empty" });
});

test("a content type is deactivated without entries and then deleted", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const { management, delivery } = createClients(baseURL);
  const { contentType, entry } = management;
  const params = { contentTypeId: "article" };
  const message = (text) => ({ message }) => assert.equal(message, text);
  const draft = await contentType.createWithId(params, { name: "Article", fields: [symbol("title")] });
  await assert.rejects(contentType.unpublish(params), rejection(400, "BadRequest", message("Not published")));
  await contentType.publish(params, draft);
  await publishEntry(management, "article", "intro", { title: "Hello" });

  await assert.rejects(contentType.delete(params), rejection(400, "BadRequest", message("Cannot delete published")));
  await assert.rejects(contentType.unpublish(params), rejection(400, "BadRequest", message("Content Type has entries")));
  await entry.unpublish({ entryId: "intro" });
  await assert.rejects(contentType.unpublish(params), rejection(400, "BadRequest", message("Content Type has entries")));
  assert.equal((await contentType.get(params)).sys.version, 2);
  await entry.delete({ entryId: "intro" });

  const deactivated = await contentType.unpublish(params);
  assert.equal(deactivated.sys.version, 3);
  assert.equal(deactivated.sys.publishedVersion, undefined);
  assert.equal(deactivated.sys.publishedCounter, 1);
  await assert.rejects(entry.create(params, { fields: {} }), rejection(400, "BadRequest"));
  await assert.rejects(delivery.getEntries({ content_type: "article" }));
  assert.match((await query(baseURL, "{ articleCollection { total } }")).errors[0].message, /articleCollection/);

  // Without an activated definition, fields can change their type.
  const changed = await contentType.update(params, { ...deactivated, fields: [symbol("title", { type: "Text" })] });
  assert.equal(changed.fields[0].type, "Text");
  await contentType.delete(params);
  await assert.rejects(contentType.get(params), rejection(404, "NotFound"));
  assert.equal((await contentType.createWithId(params, { name: "Again", fields: [] })).sys.version, 1);
});

test("content types survive a restart, and a reset restores those of the seed", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-content-types-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const options = { seedDirectory: fixture("populated"), databaseFile: join(directory, "state.db") };

  let server = await startFoliolet(t, options);
  let { management } = createClients(server.baseURL);
  const seeded = await management.contentType.getMany({});
  const article = seeded.items.find(({ sys }) => sys.id === "article");
  await management.contentType.update({ contentTypeId: "article" }, { ...article, name: "Renamed draft" });
  const note = await management.contentType.createWithId({ contentTypeId: "note" }, {
    name: "Note", fields: [symbol("title", { defaultValue: { "en-US": "Untitled" } })],
  });
  await management.contentType.publish({ contentTypeId: "note" }, note);
  await publishEntry(management, "note", "first", { title: "Kept" });
  const stored = await management.contentType.getMany({});

  // The seed is not needed, and its check still passes although the model has changed.
  const text = "{ note(id: \"first\") { title } }";
  for (const restart of [{ withoutSeed: true, databaseFile: options.databaseFile }, options]) {
    await server.stop();
    server = await startFoliolet(t, restart);
    ({ management } = createClients(server.baseURL));
    assert.deepEqual(await management.contentType.getMany({}), stored);
    assert.deepEqual((await query(server.baseURL, text)).data, { note: { title: "Kept" } });
  }

  const reset = await request(server.baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  assert.deepEqual(await management.contentType.getMany({}), seeded);
  assert.match((await query(server.baseURL, text)).errors[0].message, /note/);
  await server.stop();
  server = await startFoliolet(t, options);
  assert.deepEqual(await createClients(server.baseURL).management.contentType.getMany({}), seeded);
});

test("writes and activations of content types send no Webhooks", async (t) => {
  const { baseURL } = await startFoliolet(t);
  const send = (method, path, version) => request(baseURL, `${prefix}/content_types/${path}`, {
    method, headers: { "Content-Type": mediaType, ...(version && { "X-Contentful-Version": version }) },
    body: method === "PUT" && !path.endsWith("published") ? JSON.stringify({ name: "Note", fields: [] }) : undefined,
  });
  for (const [status, ...args] of [
    [201, "PUT", "note"], [200, "PUT", "note/published", "1"], [200, "DELETE", "note/published"], [204, "DELETE", "note"],
  ]) {
    const response = await send(...args);
    assert.equal(response.status, status);
    assert.equal(response.headers.get("x-foliolet-event"), null);
  }
});
