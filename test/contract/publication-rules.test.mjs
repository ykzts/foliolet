import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createClients, request, startFoliolet } from "./harness.mjs";

const scope = "/spaces/fixtures/environments/main";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const link = (linkType, id) => ({ sys: { type: "Link", linkType, id } });
const at = (field, locale, ...rest) => ["fields", field, locale, ...rest];

const slug = {
  id: "slug", name: "Slug", type: "Symbol", localized: true,
  validations: [{ unique: true }, { regexp: { pattern: "^[a-z]+(?:-[a-z]+)*$", flags: null } }],
};
const contentTypes = [
  {
    id: "article", name: "Article", displayField: "slug",
    fields: [
      slug,
      { id: "rank", name: "Rank", type: "Integer", validations: [{ unique: true }] },
      { id: "summary", name: "Summary", type: "Text", validations: [{ regexp: { pattern: "^such\\s", flags: "im" } }] },
      { id: "author", name: "Author", type: "Link", linkType: "Entry", validations: [{ linkContentType: ["author"] }] },
      {
        id: "related", name: "Related", type: "Array",
        items: { type: "Link", linkType: "Entry", validations: [{ linkContentType: ["article", "page"] }] },
      },
    ],
  },
  { id: "page", name: "Page", displayField: "slug", fields: [slug] },
  { id: "author", name: "Author", displayField: "name", fields: [{ id: "name", name: "Name", type: "Symbol" }] },
];
const locales = [{ code: "en-US", default: true }, { code: "de" }];
const entries = [
  { id: "first", contentType: "article", published: true, fields: { slug: { "en-US": "first", de: "erster" }, rank: { "en-US": 1 } } },
  { id: "second", contentType: "article", published: true, fields: { slug: { "en-US": "second" }, rank: { "en-US": 2 } } },
  { id: "home", contentType: "page", published: true, fields: { slug: { "en-US": "home" } } },
  { id: "writer", contentType: "author", published: true, fields: { name: { "en-US": "Writer" } } },
  { id: "unlisted", contentType: "author", fields: { name: { "en-US": "Unlisted" } } },
  { id: "teaser", contentType: "article", fields: { slug: { "en-US": "first" } } },
];

const models = {
  native: {
    option: "seedDirectory", file: "seed.json",
    content: {
      version: 1, space: "fixtures", environment: "main", locales, contentTypes,
      entries: entries.map(({ published, ...entry }) => ({ ...entry, status: published ? "published" : "draft" })),
    },
  },
  imported: {
    option: "importFile", file: "export.json",
    content: (() => {
      const sys = { space: link("Space", "fixtures"), environment: link("Environment", "main") };
      return {
        locales: locales.map((locale) => ({ ...locale, fallbackCode: null, sys })),
        contentTypes: contentTypes.map(({ id, ...type }) => ({ sys: { ...sys, id }, description: "", ...type })),
        entries: entries.map(({ id, contentType, published, fields }) => ({
          sys: {
            ...sys, id, contentType: link("ContentType", contentType),
            ...(published ? { version: 2, publishedVersion: 1, publishedCounter: 1 } : { version: 1 }),
          },
          fields,
        })),
      };
    })(),
  },
};

async function start(t, { option, file, content }) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-rules-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  await writeFile(join(directory, file), JSON.stringify(content));
  const server = await startFoliolet(t, {
    [option]: option === "importFile" ? join(directory, file) : directory,
  });
  const { management } = createClients(server.baseURL);
  const write = async (id, method, body) => {
    const { sys } = await management.entry.get({ entryId: id });
    const response = await request(server.baseURL, `${scope}/entries/${id}${body ? "" : "/published"}`, {
      method, headers: { ...cma, "X-Contentful-Version": String(sys.version) }, body: body && JSON.stringify(body),
    });
    return { status: response.status, event: response.headers.get("x-foliolet-event"), body: await response.json() };
  };
  const succeed = async (...args) => {
    const result = await write(...args);
    assert.equal(result.status, 200, JSON.stringify(result.body));
    return result;
  };
  const read = async (path) => (await request(server.baseURL, path)).json();
  const { nextSyncUrl } = await read(`${scope}/sync?initial=true`);
  const syncPath = nextSyncUrl.slice(server.baseURL.origin.length);
  const observe = async (id) => ({
    entry: await management.entry.get({ entryId: id }),
    snapshot: await read(`${scope}/entries/${id}?locale=*`).then(({ sys, fields }) => ({ id: sys.id, revision: sys.revision, fields })),
    delta: (await read(syncPath)).items,
  });
  return {
    ...server,
    save: (id, fields) => succeed(id, "PUT", { fields }),
    publish: (id) => succeed(id, "PUT"),
    unpublish: (id) => succeed(id, "DELETE"),
    // Expects a rejection and returns its errors. The saved draft stays, but a
    // rejected publication changes nothing else and queues no event.
    async reject(id, expected) {
      const before = await observe(id);
      const { status, event, body } = await write(id, "PUT");
      assert.equal(status, 422, JSON.stringify(body));
      assert.equal(event, null);
      assert.equal(body.sys.id, "ValidationFailed");
      assert.deepEqual(body.details.errors.map(({ name, path }) => [name, path]), expected);
      assert.deepEqual(await observe(id), before);
      return body.details.errors;
    },
  };
}

const sequence = ({ event }) => Number(event.split("-").at(-1));

for (const [name, model] of Object.entries(models)) {
  test(`unique values are compared with published entries from the ${name} model`, async (t) => {
    const { stopAndReadStderr, save, publish, unpublish, reject } = await start(t, model);

    // The seeded draft uses a published slug.
    const [conflict] = await reject("teaser", [["unique", at("slug", "en-US")]]);
    assert.deepEqual(conflict, {
      name: "unique", path: at("slug", "en-US"), details: "Same field value present in other entry",
      value: "first", conflicting: [link("Entry", "first")],
    });

    // The scope is one field and locale of one content type.
    const before = sequence(await save("teaser", { slug: { "en-US": "erster", de: "home" }, rank: { "en-US": 3 } }));
    assert.equal(sequence(await publish("teaser")), before + 1);
    await publish("teaser");
    await save("teaser", { slug: { "en-US": "teaser", de: "erster" }, rank: { "en-US": 2.0 } });
    await reject("teaser", [["unique", at("slug", "de")], ["unique", at("rank", "en-US")]]);

    // A draft neither reserves its value nor releases the published one.
    await save("first", { slug: { "en-US": "renamed" } });
    await save("teaser", { slug: { "en-US": "first" } });
    await reject("teaser", [["unique", at("slug", "en-US")]]);
    await save("teaser", { slug: { "en-US": "renamed" } });
    await publish("teaser");
    const [renamed] = await reject("first", [["unique", at("slug", "en-US")]]);
    assert.deepEqual(renamed.conflicting, [link("Entry", "teaser")]);

    // Unpublishing releases a value, and publishing again needs it back.
    await unpublish("teaser");
    await publish("first");
    await reject("teaser", [["unique", at("slug", "en-US")]]);
    await save("teaser", { slug: { "en-US": "first", de: "erster" }, rank: { "en-US": 1 } });
    await publish("teaser");
    assert.equal(await stopAndReadStderr(), "");
  });

  test(`expressions and linked content types are checked for the ${name} model`, async (t) => {
    const { save, publish, reject } = await start(t, model);
    await save("second", {
      slug: { "en-US": "Second", de: "zweiter_" }, summary: { "en-US": "Nonesuch" },
      author: { "en-US": link("Entry", "home") },
      related: { "en-US": [link("Entry", "first"), link("Entry", "unlisted"), link("Entry", "home"), link("Entry", "writer")] },
    });
    const errors = await reject("second", [
      ["regexp", at("slug", "de")], ["regexp", at("slug", "en-US")], ["regexp", at("summary", "en-US")],
      ["linkContentType", at("author", "en-US")],
      ["linkContentType", at("related", "en-US", 1)], ["linkContentType", at("related", "en-US", 3)],
    ]);
    assert.deepEqual(errors[2], {
      name: "regexp", path: at("summary", "en-US"), details: "Does not match /^such\\s/im", value: "Nonesuch",
    });
    assert.deepEqual(errors[4], {
      name: "linkContentType", path: at("related", "en-US", 1), value: link("Entry", "unlisted"), expected: ["article", "page"],
      details: 'The linked entry has the content type "author", expected one of: article, page',
    });

    // Drafts of an allowed type, missing entries, and the entry itself are accepted.
    await save("second", {
      slug: { "en-US": "second-part", de: null }, summary: { "en-US": "As\nSUCH\u00a0" },
      author: { "en-US": link("Entry", "unlisted") },
      related: { "en-US": [link("Entry", "teaser"), link("Entry", "absent"), link("Entry", "second")] },
    });
    await publish("second");
  });
}

test("one of several competing publications can use a unique value", async (t) => {
  const { baseURL } = await start(t, models.native);
  const { management } = createClients(baseURL);
  const rivals = await Promise.all(Array.from({ length: 5 }, () => (
    management.entry.create({ contentTypeId: "article" }, { fields: { slug: { "en-US": "contested" } } })
  )));
  const results = await Promise.allSettled(rivals.map((entry) => management.entry.publish({ entryId: entry.sys.id }, entry)));
  const winners = results.filter(({ status }) => status === "fulfilled").map(({ value }) => value.sys.id);
  assert.equal(winners.length, 1);
  for (const { reason } of results.filter(({ status }) => status === "rejected")) {
    assert.equal(reason.name, "ValidationFailed");
    assert.deepEqual(JSON.parse(reason.message).details.errors[0].conflicting, [link("Entry", winners[0])]);
  }
});

test("an unsupported expression is reported at startup and not enforced", async (t) => {
  const fields = [{ id: "slug", type: "Symbol", validations: [{ regexp: { pattern: "^(?!admin)" } }] }];
  const { stopAndReadStderr, publish } = await start(t, {
    ...models.native,
    content: {
      ...models.native.content, contentTypes: [{ id: "article", fields }],
      entries: [{ id: "admin", contentType: "article", fields: { slug: { "en-US": "admin" } } }],
    },
  });
  await publish("admin");
  assert.match(await stopAndReadStderr(), /field "slug": validation "regexp" has an unsupported expression: \/\^\(\?!admin\)\/: lookahead .*; publishing does not enforce it\n$/);
});
