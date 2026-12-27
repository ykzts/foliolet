import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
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

const constrainedFields = [
  {
    id: "title", type: "Symbol", required: true, localized: true,
    validations: [{ size: { min: 3, max: 5 }, message: "Use three to five characters" }],
  },
  { id: "summary", type: "Text", validations: [{ size: { min: 2 } }, { unique: true }] },
  { id: "rank", type: "Integer", validations: [{ range: { min: 1, max: 10 } }] },
  { id: "level", type: "Number", validations: [{ in: [0.5, 1] }] },
  {
    id: "tags", type: "Array", validations: [{ size: { max: 2 } }],
    items: { type: "Symbol", validations: [{ in: ["go", "web"] }] },
  },
];
const constrainedLocales = [
  { code: "en-US", default: true },
  { code: "de", optional: true },
];

// Both models contain one published entry whose version is 2.
const constrainedModels = {
  native: {
    option: "seedDirectory", file: "seed.json",
    content: (fields) => ({
      version: 1, space: "fixtures", environment: "main", locales: constrainedLocales,
      contentTypes: [{ id: "article", name: "Article", displayField: "title", fields: constrainedFields }],
      entries: [{ id: "intro", contentType: "article", status: "published", fields }],
    }),
  },
  imported: {
    option: "importFile", file: "export.json",
    content: (fields) => {
      const scope = { space: link("Space", "fixtures"), environment: link("Environment", "main") };
      return {
        locales: constrainedLocales.map((locale) => ({ ...locale, fallbackCode: null, sys: scope })),
        contentTypes: [{
          sys: { ...scope, id: "article" }, name: "Article", description: "", displayField: "title",
          fields: constrainedFields.map((field) => ({ validations: [], disabled: false, omitted: false, ...field })),
        }],
        entries: [{
          sys: {
            ...scope, id: "intro", contentType: link("ContentType", "article"),
            version: 2, publishedVersion: 1, publishedCounter: 1,
          },
          fields,
        }],
      };
    },
  },
};

for (const [name, { option, file, content }] of Object.entries(constrainedModels)) {
  test(`publication enforces the validations of a content type from the ${name} model`, async (t) => {
    const received = [];
    const receiver = createServer(async (req, res) => {
      const { sys } = JSON.parse((await req.toArray()).join(""));
      received.push([req.headers["x-contentful-topic"], sys.version]);
      res.writeHead(204).end();
    });
    receiver.listen(0, "127.0.0.1");
    await once(receiver, "listening");
    t.after(() => receiver.close());

    const directory = await mkdtemp(join(tmpdir(), "foliolet-constraints-"));
    t.after(() => rm(directory, { recursive: true, force: true }));
    const valid = { title: { "en-US": "Intro" }, rank: { "en-US": 5 } };
    await writeFile(join(directory, file), JSON.stringify(content(valid)));
    const options = {
      [option]: option === "importFile" ? join(directory, file) : directory,
      databaseFile: join(directory, "state.db"),
      webhooks: [{
        name: "rebuild", url: `http://127.0.0.1:${receiver.address().port}`,
        topics: ["ContentManagement.Entry.publish"],
      }],
    };

    const params = { entryId: "intro" };
    const path = "/spaces/fixtures/environments/main/entries/intro/published";
    const publish = (baseURL, version) => request(baseURL, path, {
      method: "PUT",
      headers: { Accept: "application/vnd.contentful.management.v1+json", "X-Contentful-Version": String(version) },
    });
    const checkModel = async ({ baseURL }) => {
      const model = await createClients(baseURL).management.contentType.get({ contentTypeId: "article" });
      assert.deepEqual(model.fields.map(({ validations }) => validations), constrainedFields.map(({ validations }) => validations));
      assert.deepEqual(model.fields.at(-1).items, constrainedFields.at(-1).items);
    };
    const stopAndCheckWarnings = async (server) => {
      const warnings = (await server.stopAndReadStderr()).match(/warning: .*/g);
      assert.equal(warnings.length, 1);
      assert.match(warnings[0], /field "summary": validation "unique" is not supported for type "Text"/);
    };

    let server = await startFoliolet(t, options);
    await checkModel(server);
    let { management, delivery } = createClients(server.baseURL);
    const snapshot = await delivery.withAllLocales.getEntry("intro");
    let entry = await management.entry.get(params);
    const save = async (fields) => {
      entry = await management.entry.update(params, { ...entry, fields });
    };

    // A draft can break every rule, and values of all locales are reported.
    const at = (field, locale, ...rest) => ["fields", field, locale, ...rest];
    for (const [fields, expected] of [
      [{ title: { "en-US": "ab", de: "abcdef" } }, [["size", at("title", "de")], ["size", at("title", "en-US")]]],
      [{ title: { "en-US": "" } }, [["size", at("title", "en-US")], ["required", at("title", "en-US")]]],
      [{ rank: { "en-US": 5 } }, [["required", at("title", "en-US")]]],
      [{ ...valid, summary: { "en-US": "a" }, rank: { "en-US": 0 }, level: { "en-US": 0.75 } }, [
        ["size", at("summary", "en-US")], ["range", at("rank", "en-US")], ["in", at("level", "en-US")],
      ]],
      [{ ...valid, rank: { "en-US": 11 }, tags: { "en-US": ["go", "news", "web"] } }, [
        ["range", at("rank", "en-US")], ["size", at("tags", "en-US")], ["in", at("tags", "en-US", 1)],
      ]],
    ]) {
      await save(fields);
      await assert.rejects(management.entry.publish(params, entry), rejection("ValidationFailed", expected));
      assert.deepEqual(await management.entry.get(params), entry);
      assert.deepEqual(await delivery.withAllLocales.getEntry("intro"), snapshot);
    }

    // The stored model still rejects the draft after a restart.
    await stopAndCheckWarnings(server);
    server = await startFoliolet(t, options);
    await checkModel(server);
    ({ management, delivery } = createClients(server.baseURL));
    const rejected = await publish(server.baseURL, entry.sys.version);
    assert.equal(rejected.status, 422);
    assert.equal(rejected.headers.get("x-foliolet-event"), null);
    const [rankError] = (await rejected.json()).details.errors;
    assert.deepEqual(rankError, {
      name: "range", path: at("rank", "en-US"), details: "Value must be between 1 and 10", min: 1, max: 10, value: 11,
    });
    assert.deepEqual(await delivery.withAllLocales.getEntry("intro"), snapshot);

    // Corrected values can equal a limit, and optional fields can be null or missing.
    const versions = [];
    for (const fields of [
      { title: { "en-US": "abc", de: "abcde" }, rank: { "en-US": 1 }, level: { "en-US": 0.5 }, tags: { "en-US": ["go", "web"] } },
      { title: { "en-US": "abcde", de: null }, summary: { "en-US": null }, rank: { "en-US": 10 } },
    ]) {
      await save(fields);
      versions.push(entry.sys.version + 1);
      const response = await publish(server.baseURL, entry.sys.version);
      assert.equal(response.status, 200);
      const event = response.headers.get("x-foliolet-event");
      assert.equal((await request(server.baseURL, `/__foliolet/deliveries/${event}?wait_ms=2000`)).status, 200);
      entry = await management.entry.get(params);
      const stored = await request(server.baseURL, "/spaces/fixtures/environments/main/entries/intro?locale=*");
      assert.deepEqual((await stored.json()).fields, fields);
    }
    assert.deepEqual(received, versions.map((version) => ["ContentManagement.Entry.publish", version]));
    await stopAndCheckWarnings(server);
  });
}
