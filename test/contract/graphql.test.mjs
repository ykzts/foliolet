import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/graphql/", import.meta.url));
const graphPath = "/content/v1/spaces/fixtures";

async function query(baseURL, document, variables, operationName, path = graphPath) {
  const response = await request(baseURL, path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query: document, variables, operationName }),
  });
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("Content-Type"), "application/json");
  return response.json();
}

async function data(...args) {
  const response = await query(...args);
  assert.equal(response.errors, undefined, JSON.stringify(response.errors));
  return response.data;
}

function linkError(path, field, linkId, {
  code = "UNRESOLVABLE_LINK", linkType = "Entry", linkingEntryId = "second",
} = {}) {
  return { path, code, details: { type: "Article", field, linkType, linkId, linkingEntryId } };
}

// Compares everything except the wording and the exact position in the document.
function assertLinkErrors(errors, expected) {
  assert.deepEqual(errors?.map(({ path, extensions }) => ({ path, ...extensions.contentful })), expected);
  for (const { message, locations, extensions } of errors) {
    assert.ok(message.includes(extensions.contentful.details.linkId), message);
    assert.equal(locations.length, 1);
    assert.ok(locations[0].line > 0 && locations[0].column > 0);
  }
}

test("GraphQL lists and follows published links using the Delivery locale and search rules", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const list = `
    query List($locale: String!, $featured: Boolean!, $limit: Int!, $order: [ArticleOrder!]) {
      articleCollection(
        locale: $locale, where: { featured: $featured }, order: $order, skip: 1, limit: $limit
      ) {
        total skip limit
        items {
          sys { id }
          title
          body
          rank
          score
          featured
          releaseDate
          author { name original: name(locale: "en-US") }
          reference { __typename ... on Author { name } }
          hero { url title }
        }
      }
    }
    query Unused { article(id: "second") { title } }
  `;
  assert.deepEqual(await data(baseURL, list, {
    locale: "en-GB", featured: true, limit: 1, order: ["rank_ASC", "sys_id_DESC"],
  }, "List"), {
    articleCollection: {
      total: 2, skip: 1, limit: 1,
      items: [{
        sys: { id: "intro" }, title: "Colour", body: "Article body", rank: 2, score: 2.5,
        featured: true, releaseDate: "2024-01-01",
        author: { name: "Ada GB", original: "Ada" },
        reference: { __typename: "Author", name: "Ada GB" },
        hero: { url: "https://images.example.invalid/cover.png", title: "Cover" },
      }],
    },
  });

  const params = new URLSearchParams({
    query: `query Detail($id: String!) {
      article(id: $id, locale: "en-GB") { title author { name } reference { sys { id } } }
    }`,
    variables: JSON.stringify({ id: "second" }),
    operationName: "Detail",
  });
  const response = await request(baseURL, `${graphPath}/environments/main?${params}`);
  assert.equal(response.status, 200);
  const partial = await response.json();
  assert.deepEqual(partial.data, { article: { title: "Second", author: null, reference: null } });
  assertLinkErrors(partial.errors, [
    linkError(["article", "author"], "author", "missing"),
    linkError(["article", "reference"], "reference", "draft-writer"),
  ]);

  assert.deepEqual(await data(baseURL, `{
    regional: articleCollection(locale: "en-GB", where: {title: "Colour", releaseDate: "2024-01-01"}) {
      total items { sys { id } }
    }
    none: articleCollection(where: { title: "Colour" }) { total items { sys { id } } }
    pastEnd: articleCollection(skip: 10) { total items { sys { id } } }
    wrongType: article(id: "writer") { title }
    draft: article(id: "draft") { title }
  }`), {
    regional: { total: 1, items: [{ sys: { id: "intro" } }] },
    none: { total: 0, items: [] },
    pastEnd: { total: 2, items: [] },
    wrongType: null, draft: null,
  });
});

test("GraphQL exposes substring filters on eligible fields and validates their inputs", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const metadata = await data(baseURL, `{
    article: __type(name: "ArticleFilter") { inputFields { name type { kind name } } }
    asset: __type(name: "AssetFilter") { inputFields { name } }
  }`);
  assert.deepEqual(
    metadata.article.inputFields.filter(({ name }) => name.endsWith("_contains"))
      .sort((a, b) => a.name.localeCompare(b.name)),
    ["body_contains", "title_contains"].map((name) => ({ name, type: { kind: "SCALAR", name: "String" } })),
  );
  assert.deepEqual(metadata.asset.inputFields.map(({ name }) => name), ["sys"]);

  for (const [where, message] of [
    ["rank_contains: \"12\"", /rank_contains/],
    ["content_contains: \"body\"", /content_contains/],
    ["tags_contains: \"guide\"", /tags_contains/],
    ["title_contains: 12", /String/],
    ['title_contains: ""', /title_contains.*at least 2 characters/],
    ['title_contains: "京"', /title_contains.*at least 2 characters/],
  ]) {
    const result = await query(baseURL, `{ articleCollection(where: { ${where} }) { total } }`);
    assert.match(result.errors?.[0]?.message ?? "", message, where);
  }
  const badVariable = await query(baseURL, `query ($where: ArticleFilter!) {
    articleCollection(where: $where) { total }
  }`, { where: { title_contains: ["olo"] } });
  assert.deepEqual(badVariable.errors?.[0]?.path, ["variable", "where", "title_contains"]);
});

test("GraphQL substring filters use the selected locale, view, and collection page", async (t) => {
  const seed = JSON.parse(await readFile(join(seedDirectory, "seed.json"), "utf8"));
  seed.locales.push({ code: "ja-JP", fallback: "en-US" });
  seed.entries.push(
    {
      id: "kyoto", contentType: "article", status: "published",
      fields: { title: { "en-US": "Color Guide", "ja-JP": "京都の旅" }, featured: { "en-US": true } },
    },
    {
      id: "excluded", contentType: "article", status: "published",
      fields: { title: { "en-US": "Colors" }, featured: { "en-US": false } },
    },
    {
      id: "untitled", contentType: "article", status: "published",
      fields: { featured: { "en-US": true } },
    },
  );
  const directory = await mkdtemp(join(tmpdir(), "foliolet-graphql-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  await writeFile(join(directory, "seed.json"), JSON.stringify(seed));
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory: directory, preview: true });

  assert.deepEqual(await data(baseURL, `{
    page: articleCollection(locale: "en-GB", where: {title_contains: "LO", featured: true},
      order: title_ASC, skip: 1, limit: 1) { total skip limit items { title } }
    both: articleCollection(where: {title: "Color", title_contains: "olo"}) { total items { title } }
    mismatch: articleCollection(where: {title: "Color", title_contains: "guide"}) { total }
    text: articleCollection(locale: "en-GB", where: {body_contains: "CLE BO"}) { total items { body } }
    missing: articleCollection(where: {sys: {id: "untitled"}, title_contains: "olo"}) { total }
  }`), {
    page: { total: 2, skip: 1, limit: 1, items: [{ title: "Colour" }] },
    both: { total: 1, items: [{ title: "Color" }] },
    mismatch: { total: 0 },
    text: { total: 1, items: [{ body: "Article body" }] },
    missing: { total: 0 },
  });

  const { management } = createClients(baseURL);
  const kyoto = await management.entry.get({ entryId: "kyoto" });
  kyoto.fields.title["ja-JP"] = "大阪の旅";
  await management.entry.update({ entryId: "kyoto" }, kyoto);

  const document = `query ($where: ArticleFilter!, $preview: Boolean) {
    articleCollection(locale: "ja-JP", preview: $preview, where: $where) { total items { title } }
  }`;
  const collection = (titles) => ({
    articleCollection: { total: titles.length, items: titles.map((title) => ({ title })) },
  });
  for (const [url, preview, expected] of [
    [baseURL, false, ["京都の旅"]],
    [previewURL, false, ["京都の旅"]],
    [previewURL, true, []],
  ]) {
    assert.deepEqual(await data(url, document, { where: { title_contains: "京都" }, preview }), collection(expected));
  }
  assert.deepEqual(await data(baseURL, document, { where: { title_contains: "大阪" } }), collection([]));
  assert.deepEqual(await data(previewURL, document, {
    where: { title_contains: "大阪" }, preview: true,
  }), collection(["大阪の旅"]));
});

test("GraphQL reports broken links next to the available data", async (t) => {
  const link = (linkType, id) => ({ "en-US": { sys: { type: "Link", linkType, id } } });
  // Management rejects a link to an entry of the wrong type, but a seed can have one.
  const seed = JSON.parse(await readFile(join(seedDirectory, "seed.json"), "utf8"));
  seed.entries.push({
    id: "third",
    contentType: "article",
    status: "published",
    fields: {
      title: { "en-US": "Third" },
      author: link("Entry", "intro"),
      reference: { "en-US": null },
      hero: link("Asset", "banner"),
    },
  });
  const directory = await mkdtemp(join(tmpdir(), "foliolet-graphql-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  await writeFile(join(directory, "seed.json"), JSON.stringify(seed));

  const { baseURL } = await startFoliolet(t, { seedDirectory: directory });
  const { management } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");

  const document = `{
    articleCollection(order: sys_id_ASC) {
      items {
        title
        writer: author { name }
        again: author { __typename }
        reference { sys { id } }
        hero { title }
      }
    }
  }`;
  const intro = {
    title: "Color", writer: { name: "Ada" }, again: { __typename: "Author" },
    reference: { sys: { id: "writer" } }, hero: { title: "Cover" },
  };
  const empty = { writer: null, again: null, reference: null, hero: null };
  const at = (index, field) => ["articleCollection", "items", index, field];
  const wrongType = { code: "UNEXPECTED_LINKED_CONTENT_TYPE", linkingEntryId: "third" };
  const thirdErrors = [
    linkError(at(2, "writer"), "author", "intro", wrongType),
    linkError(at(2, "again"), "author", "intro", wrongType),
  ];

  const before = await query(baseURL, document);
  assert.deepEqual(before.data.articleCollection.items, [
    intro, { title: "Second", ...empty }, { title: "Third", ...empty },
  ]);
  // The second article has no hero, and the third has a null reference.
  assertLinkErrors(before.errors, [
    linkError(at(1, "writer"), "author", "missing"),
    linkError(at(1, "again"), "author", "missing"),
    linkError(at(1, "reference"), "reference", "draft-writer"),
    ...thirdErrors,
    linkError(at(2, "hero"), "hero", "banner", { linkType: "Asset", linkingEntryId: "third" }),
  ]);
  assert.match(before.errors[3].message, /'article'.*'author'/);

  const missing = await environment.createEntryWithId("author", "missing", {
    fields: { name: { "en-US": "Grace" } },
  });
  await missing.publish();
  await (await environment.getEntry("draft-writer")).publish();
  const banner = await environment.createAssetWithId("banner", {
    fields: {
      title: { "en-US": "Banner" },
      file: { "en-US": { url: "//example.invalid/banner.png", fileName: "banner.png", contentType: "image/png" } },
    },
  });
  await banner.publish();

  const after = await query(baseURL, document);
  assert.deepEqual(after.data.articleCollection.items, [
    intro,
    {
      title: "Second", writer: { name: "Grace" }, again: { __typename: "Author" },
      reference: { sys: { id: "draft-writer" } }, hero: null,
    },
    { title: "Third", ...empty, hero: { title: "Banner" } },
  ]);
  assertLinkErrors(after.errors, thirdErrors);
});

test("GraphQL validates requests and exposes the supported schema through introspection", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const previewDraft = await request(previewURL, "/spaces/fixtures/entries/draft");
  assert.equal(previewDraft.status, 200);
  assert.equal((await previewDraft.json()).fields.title, "Draft");
  const metadata = await data(baseURL, `{
    __type(name: "Article") { fields { name } }
    __schema { queryType { fields { name } } mutationType { name } subscriptionType { name } }
  }`);
  assert.deepEqual(metadata.__type.fields.map(({ name }) => name).sort(), [
    "author", "body", "content", "featured", "galleryCollection", "hero", "mentionsCollection", "rank", "reference",
    "relatedCollection", "releaseDate", "score", "sourcesCollection", "sys", "tags", "title",
  ]);
  assert.deepEqual(metadata.__schema.queryType.fields.map(({ name }) => name).sort(), [
    "article", "articleCollection", "asset", "assetCollection", "author", "authorCollection",
  ]);
  assert.equal(metadata.__schema.mutationType, null);
  assert.equal(metadata.__schema.subscriptionType, null);

  for (const [document, message] of [
    ["{ article(id: \"intro\") { invalidField } }", /invalidField/i],
    ["{ article(id: \"intro\") { title { id } } }", /String|title|selection/i],
    ["{ article(id: \"intro\") { author } }", /author|selection/i],
    ["{ articleCollection(where: {extra: 1}) { total } }", /ArticleFilter/i],
    ["mutation { article(id: \"intro\") { title } }", /operation|mutation/i],
    ["subscription { article(id: \"intro\") { title } }", /operation|subscription/i],
    ["{ article(id: \"draft\", preview: true) { title } }", /preview/i],
    ["{ articleCollection(preview: true) { total } }", /preview/i],
    ["{ article(id: \"intro\") { author(preview: true) { name } } }", /preview/i],
    ["{ articleCollection(locale: \"*\") { total } }", /locale/i],
    ["{ articleCollection(locale: \"de-DE\") { total } }", /locale/i],
    ["{ articleCollection(skip: -1) { total } }", /skip/i],
    ["{ articleCollection(limit: 1001) { total } }", /limit/i],
    ["{ article(id: \"intro\") { tags { id } } }", /String/],
    ["{ article(id: \"intro\") { relatedCollection } }", /relatedCollection|selection/i],
    ["{ article(id: \"intro\") { relatedCollection(order: title_ASC) { total } } }", /order/i],
    ["{ article(id: \"intro\") { relatedCollection(preview: true) { total } } }", /preview/i],
    ["{ article(id: \"intro\") { relatedCollection(locale: \"*\") { total } } }", /locale/i],
    ["{ article(id: \"intro\") { galleryCollection(skip: -1) { total } } }", /skip/i],
    ["{ article(id: \"intro\") { galleryCollection(limit: 1001) { total } } }", /limit/i],
  ]) {
    const result = await query(baseURL, document);
    assert.match(result.errors?.[0]?.message ?? "", message, document);
  }

  const ambiguous = await query(baseURL, "query A { __typename } query B { __typename }");
  assert.match(ambiguous.errors?.[0]?.message ?? "", /operation/i);
  const missingVariable = await query(baseURL, "query A($id: String!) { article(id: $id) { title } }");
  assert.deepEqual(missingVariable.errors?.[0]?.path, ["variable", "id"]);

  const badBoolean = await query(baseURL, "query A($featured: Boolean!) { articleCollection(where: { featured: $featured }) { total } }", {
    featured: "true",
  });
  assert.deepEqual(badBoolean.errors?.[0]?.path, ["variable", "featured"]);

  assert.deepEqual(await data(baseURL, `query A($include: Boolean!) {
    article(id: "intro", locale: null) { ...Title @include(if: $include) body @skip(if: $include) }
  }
  fragment Title on Article { title }`, { include: true }), { article: { title: "Color" } });

  for (const [path, options, status] of [
    [`${graphPath}/environments/missing`, {}, 404],
    ["/content/v1/spaces/missing", {}, 404],
    [graphPath, { method: "PUT" }, 405],
    [graphPath, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{\"query\":{}" }, 400],
  ]) {
    const response = await request(baseURL, path, options);
    assert.equal(response.status, status);
    assert.equal((await response.json()).errors.length, 1);
  }
});

test("GraphQL describes array fields by their declared items", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const metadata = await data(baseURL, `{
    article: __type(name: "Article") {
      fields { name args { name defaultValue } type { kind name ofType { name } } }
    }
    items: __type(name: "ArticleSourcesItem") { kind possibleTypes { name } }
    entries: __type(name: "EntryCollection") { fields { name type { ofType { kind ofType { name } } } } }
  }`);
  const fields = Object.fromEntries(metadata.article.fields.map((field) => [field.name, field]));
  assert.deepEqual(fields.tags, {
    name: "tags", args: [{ name: "locale", defaultValue: null }],
    type: { kind: "LIST", name: null, ofType: { name: "String" } },
  });
  for (const [name, type] of [
    ["relatedCollection", "ArticleCollection"], ["sourcesCollection", "ArticleSourcesCollection"],
    ["mentionsCollection", "EntryCollection"], ["galleryCollection", "AssetCollection"],
  ]) {
    assert.deepEqual(fields[name], {
      name,
      args: [
        { name: "locale", defaultValue: null }, { name: "preview", defaultValue: null },
        { name: "skip", defaultValue: "0" }, { name: "limit", defaultValue: "100" },
      ],
      type: { kind: "OBJECT", name: type, ofType: null },
    });
  }
  assert.equal(metadata.items.kind, "UNION");
  assert.deepEqual(metadata.items.possibleTypes.map(({ name }) => name).sort(), ["Article", "Author"]);
  assert.deepEqual(metadata.entries.fields.find(({ name }) => name === "items").type, {
    ofType: { kind: "LIST", ofType: { name: "Entry" } },
  });
});

test("GraphQL pages through arrays of symbols and links in their stored order", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const document = `query Arrays($id: String!, $locale: String, $skip: Int, $limit: Int) {
    article(id: $id, locale: $locale) {
      tags
      relatedCollection { total skip limit items { sys { id } } }
      page: relatedCollection(skip: $skip, limit: $limit) { total skip limit items { title } }
      sourcesCollection {
        items { __typename ... on Author { name } ... on Article { title } ... on Entry { sys { id } } }
      }
      mentionsCollection { total items { __typename sys { id } ... on Author { name } } }
      galleryCollection { total items { title url } }
      original: galleryCollection(locale: "en-US", limit: 1) { total items { title } }
    }
  }`;
  const cover = { title: "Cover", url: "https://images.example.invalid/cover.png" };
  const second = { sys: { id: "second" } };
  const { data: published, errors } = await query(baseURL, document, { id: "intro", skip: 3, limit: 2 });
  const broken = (alias, index, field, linkId, options) => (
    linkError(["article", alias, "items", index], field, linkId, { linkingEntryId: "intro", ...options })
  );
  assertLinkErrors(errors, [
    broken("relatedCollection", 1, "relatedCollection", "missing"),
    broken("relatedCollection", 3, "relatedCollection", "draft"),
    broken("relatedCollection", 5, "relatedCollection", "writer", { code: "UNEXPECTED_LINKED_CONTENT_TYPE" }),
    broken("page", 0, "relatedCollection", "draft"),
    broken("mentionsCollection", 1, "mentionsCollection", "draft-writer"),
    broken("galleryCollection", 2, "galleryCollection", "draft-image", { linkType: "Asset" }),
  ]);
  assert.deepEqual(published, {
    article: {
      tags: ["color", "guide"],
      relatedCollection: {
        total: 6, skip: 0, limit: 100, items: [second, null, { sys: { id: "intro" } }, null, second, null],
      },
      page: { total: 6, skip: 3, limit: 2, items: [null, { title: "Second" }] },
      sourcesCollection: {
        items: [
          { __typename: "Author", name: "Ada", sys: { id: "writer" } },
          { __typename: "Article", title: "Second", ...second },
        ],
      },
      mentionsCollection: {
        total: 3, items: [
          { __typename: "Article", ...second }, null, { __typename: "Author", sys: { id: "writer" }, name: "Ada" },
        ],
      },
      galleryCollection: {
        total: 3, items: [{ title: "Color detail", url: "https://images.example.invalid/detail.png" }, cover, null],
      },
      original: { total: 3, items: [{ title: "Color detail" }] },
    },
  });

  // The totals need no targets, so they report no broken links.
  assert.deepEqual(await data(baseURL, `{ article(id: "intro") { relatedCollection { total } } }`), {
    article: { relatedCollection: { total: 6 } },
  });

  const { data: regional } = await query(baseURL, document, { id: "intro", locale: "en-GB", skip: 10, limit: 0 });
  assert.deepEqual(regional.article.tags, ["colour", "guide"]);
  assert.deepEqual(regional.article.page, { total: 6, skip: 10, limit: 0, items: [] });
  assert.equal(regional.article.sourcesCollection.items[0].name, "Ada GB");
  assert.deepEqual(regional.article.galleryCollection, { total: 1, items: [cover] });
  assert.deepEqual(regional.article.original, { total: 3, items: [{ title: "Color detail" }] });

  const empty = { total: 0, items: [] };
  assert.deepEqual(await data(baseURL, `{
    article(id: "second") {
      tags regional: tags(locale: "en-GB")
      relatedCollection { total items { title } }
      mentionsCollection { total items { sys { id } } }
      galleryCollection { total items { title } }
    }
  }`), {
    article: {
      tags: ["guide"], regional: [],
      relatedCollection: empty, mentionsCollection: empty, galleryCollection: empty,
    },
  });
});

test("GraphQL link arrays follow publication changes and previews", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const { management } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");
  async function check(title, draftTitle = title) {
    const page = (value) => ({ total: 6, items: [value === null ? null : { title: value }] });
    const { data: result, errors } = await query(previewURL, `{
      article(id: "intro") {
        relatedCollection(skip: 3, limit: 1) { total items { title } }
        drafts: relatedCollection(skip: 3, limit: 1, preview: true) { total items { title } }
      }
      inherited: article(id: "intro", preview: true) {
        relatedCollection(skip: 3, limit: 1) { total items { title } }
      }
    }`);
    assert.deepEqual(result, {
      article: { relatedCollection: page(title), drafts: page(draftTitle) },
      inherited: { relatedCollection: page(draftTitle) },
    });
    if (title === null) {
      assertLinkErrors(errors, [
        linkError(["article", "relatedCollection", "items", 0], "relatedCollection", "draft", { linkingEntryId: "intro" }),
      ]);
    } else {
      assert.equal(errors, undefined);
    }
  }

  await check(null, "Draft");
  let draft = await environment.getEntry("draft");
  draft = await draft.publish();
  await check("Draft");
  draft.fields.title["en-US"] = "Unpublished edit";
  draft = await draft.update();
  await check("Draft", "Unpublished edit");
  await draft.unpublish();
  await check(null, "Unpublished edit");
});

test("GraphQL limits the traversal of nested collections", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  // Each level doubles the visited articles, because the selected link leads back
  // to the article. The titles use up most of the limit, since following a link
  // is much slower than reading a field.
  const titles = Array.from({ length: 100 }, (_, index) => `title${index}: title`);
  const levels = Array.from({ length: 20 }, (_, level) => `fragment Level${level} on Article {
    ...Titles
    a: relatedCollection(skip: 2, limit: 1) { items { ...Level${level + 1} } }
    b: relatedCollection(skip: 2, limit: 1) { items { ...Level${level + 1} } }
  }`);
  const result = await query(baseURL, `{ article(id: "intro") { ...Level0 } }
    fragment Titles on Article { ${titles.join(" ")} }
    ${levels.join("\n")}
    fragment Level20 on Article { title }`);
  assert.equal(result.data ?? null, null);
  assert.equal(result.errors.length, 1);
  assert.match(result.errors[0].message, /limit/i);
});

test("GraphQL reads publication changes and reset at the same point as Delivery", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { management, delivery } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");

  async function check(expected) {
    const { data: result, errors } = await query(baseURL, `query State($id: String!) {
      author(id: $id) { name }
      authorCollection(where: { sys: { id: $id } }) { total items { name } }
      article(id: "second") { author { name } }
    }`, { id: "missing" });
    const names = expected === null ? [] : [{ name: expected }];
    const author = names[0] ?? null;
    assert.deepEqual(result, {
      author, authorCollection: { total: names.length, items: names }, article: { author },
    });
    if (expected === null) {
      assertLinkErrors(errors, [linkError(["article", "author"], "author", "missing")]);
    } else {
      assert.equal(errors, undefined);
    }
    const entries = await delivery.getEntries({ "sys.id": "missing" });
    assert.deepEqual(entries.items.map((item) => item.fields), names);
  }

  let author = await environment.createEntryWithId("author", "missing", {
    fields: { name: { "en-US": "First publication" } },
  });
  await check(null);
  author = await author.publish();
  await check("First publication");
  author.fields.name["en-US"] = "Second publication";
  author = await author.update();
  await check("First publication");
  author = await author.publish();
  await check("Second publication");
  author = await author.unpublish();
  await check(null);
  await author.publish();
  const response = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(response.status, 204);
  await check(null);
});

test("GraphQL preview selects drafts and passes the selection to links", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const { management } = createClients(baseURL);
  const link = (linkType, id) => ({ "en-US": { sys: { type: "Link", linkType, id } } });

  // The published writer, cover and intro get edits that stay unpublished.
  const writer = await management.entry.get({ entryId: "writer" });
  writer.fields.name = { "en-US": "Ada draft" };
  await management.entry.update({ entryId: "writer" }, writer);
  const cover = await management.asset.get({ assetId: "cover" });
  cover.fields.title["en-US"] = "Cover draft";
  cover.fields.file["en-US"].fileName = "cover.png"; // which Management requires
  await management.asset.update({ assetId: "cover" }, cover);
  const intro = await management.entry.get({ entryId: "intro" });
  Object.assign(intro.fields, { title: { "en-US": "Color draft" }, rank: { "en-US": 9 } });
  await management.entry.update({ entryId: "intro" }, intro);
  const draft = await management.entry.get({ entryId: "draft" });
  Object.assign(draft.fields, {
    rank: { "en-US": 5 }, author: link("Entry", "writer"), reference: link("Entry", "draft-writer"), hero: link("Asset", "cover"),
  });
  await management.entry.update({ entryId: "draft" }, draft);

  const document = `query Page($preview: Boolean) {
    article(id: "intro", locale: "en-GB", preview: $preview) {
      title
      author { name }
      reference { ... on Author { name } }
      hero { title }
      publishedAuthor: author(preview: false) { name }
      publishedHero: hero(preview: false) { title }
    }
    draft: article(id: "draft", preview: $preview) { title hero { title } reference { sys { id } } }
    published: article(id: "intro", locale: "en-GB") { title author { name } hero { title } }
    second: article(id: "second", preview: false) { reference { sys { id } } }
    asset(id: "cover", preview: $preview) { title }
    assetCollection(preview: $preview, where: { sys: { id: "cover" } }) { total items { title } }
  }`;
  const published = {
    title: "Colour", author: { name: "Ada GB" }, hero: { title: "Cover" },
  };
  const publishedView = {
    article: {
      ...published, reference: { name: "Ada GB" },
      publishedAuthor: { name: "Ada GB" }, publishedHero: { title: "Cover" },
    },
    draft: null, published, second: { reference: null },
    asset: { title: "Cover" }, assetCollection: { total: 1, items: [{ title: "Cover" }] },
  };
  // The article "second" is always published here, but links to a draft.
  const read = async (base, variables) => {
    const { data: result, errors } = await query(base, document, variables);
    assertLinkErrors(errors, [linkError(["second", "reference"], "reference", "draft-writer")]);
    return result;
  };
  // The drafts lost their translations, so they fall back to the default locale.
  assert.deepEqual(await read(previewURL, { preview: true }), {
    article: {
      title: "Color draft", author: { name: "Ada draft" }, reference: { name: "Ada draft" }, hero: { title: "Cover draft" },
      publishedAuthor: { name: "Ada GB" }, publishedHero: { title: "Cover" },
    },
    draft: { title: "Draft", hero: { title: "Cover draft" }, reference: { sys: { id: "draft-writer" } } },
    published, second: { reference: null },
    asset: { title: "Cover draft" }, assetCollection: { total: 1, items: [{ title: "Cover draft" }] },
  });
  for (const base of [baseURL, previewURL]) {
    for (const variables of [{ preview: false }, { preview: null }, {}]) {
      assert.deepEqual(await read(base, variables), publishedView, JSON.stringify(variables));
    }
  }

  // A link of a published entry can lead to a draft, and that of a draft to a publication.
  const overrides = await query(previewURL, `{
    second: article(id: "second") { reference(preview: true) { sys { id } } }
    draft: article(id: "draft", preview: true) { reference(preview: false) { sys { id } } author(preview: false) { name } }
  }`);
  assert.deepEqual(overrides.data, {
    second: { reference: { sys: { id: "draft-writer" } } },
    draft: { reference: null, author: { name: "Ada" } },
  });
  assertLinkErrors(overrides.errors, [
    linkError(["draft", "reference"], "reference", "draft-writer", { linkingEntryId: "draft" }),
  ]);

  const page = (total, ...ids) => ({ total, items: ids.map((id) => ({ sys: { id } })) });
  assert.deepEqual(await data(previewURL, `{
    drafts: articleCollection(preview: true, order: rank_DESC) { ...Page }
    second: articleCollection(preview: true, order: rank_DESC, skip: 1, limit: 1) { ...Page }
    title: articleCollection(preview: true, where: { title: "Color draft" }) { ...Page }
    replaced: articleCollection(preview: true, locale: "en-GB", where: { title: "Colour" }) { ...Page }
    fallback: articleCollection(preview: true, locale: "en-GB", where: { title: "Color draft" }) { ...Page }
    published: articleCollection(order: rank_DESC, where: { featured: true }) { ...Page }
    links: articleCollection(preview: true, where: { sys: { id: "draft" } }) {
      items { author { name } published: author(preview: false) { name } }
    }
  }
  fragment Page on ArticleCollection { total items { sys { id } } }`), {
    drafts: page(3, "intro", "draft", "second"),
    second: page(3, "draft"),
    title: page(1, "intro"),
    replaced: page(0),
    fallback: page(1, "intro"),
    published: page(2, "intro", "second"),
    links: { items: [{ author: { name: "Ada draft" }, published: { name: "Ada" } }] },
  });
});

test("GraphQL keeps drafts on the preview address and away from other sites", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const document = `{ article(id: "draft", preview: true) { title } }`;
  const post = (base, headers) => request(base, graphPath, {
    method: "POST", headers: { "Content-Type": "application/json", ...headers }, body: JSON.stringify({ query: document }),
  });

  for (const headers of [{}, { host: previewURL.host }, { authorization: "Bearer preview" }, { origin: "http://localhost:3000" }]) {
    const response = await post(baseURL, headers);
    assert.equal(response.headers.get("access-control-allow-origin"), "*");
    const result = await response.json();
    assert.deepEqual(result.data, { article: null });
    assert.match(result.errors[0].message, /--preview-addr/);
    assert.deepEqual(result.errors[0].path, ["article"]);
  }
  // A rejected selection leaves the published ones of the same request intact.
  const mixed = await query(baseURL, `{
    article(id: "intro") { title author(preview: true) { name } }
    articleCollection(preview: true) { total }
  }`);
  assert.deepEqual(mixed.data, { article: { title: "Color", author: null }, articleCollection: null });
  assert.deepEqual(mixed.errors.map(({ path }) => path), [["article", "author"], ["articleCollection"]]);

  const local = await post(previewURL, { origin: "http://localhost:3000" });
  assert.equal(local.status, 200);
  assert.equal(local.headers.get("access-control-allow-origin"), "http://localhost:3000");
  assert.equal(local.headers.get("vary"), "Origin");
  assert.deepEqual(await local.json(), { data: { article: { title: "Draft" } } });
  const foreign = await post(previewURL, { origin: "https://attacker.example" });
  assert.equal(foreign.status, 403);
  assert.equal(foreign.headers.get("access-control-allow-origin"), null);
  assert.ok(!(await foreign.text()).includes("Draft"));

  const preflight = await request(previewURL, graphPath, {
    method: "OPTIONS", headers: { origin: "http://localhost:3000", "Access-Control-Request-Method": "POST" },
  });
  assert.equal(preflight.status, 204);
  assert.equal(preflight.headers.get("access-control-allow-origin"), "http://localhost:3000");
  assert.match(preflight.headers.get("access-control-allow-methods"), /POST/);

  // Only the argument selects drafts, in GET requests too.
  const get = async (base, params) => {
    const response = await request(base, `${graphPath}/environments/main?${new URLSearchParams(params)}`);
    return [response.status, await response.json()];
  };
  assert.deepEqual(await get(previewURL, { query: document }), [200, { data: { article: { title: "Draft" } } }]);
  for (const base of [baseURL, previewURL]) {
    const [status, result] = await get(base, { query: "{ __typename }", preview: "true" });
    assert.equal(status, 400);
    assert.match(result.errors[0].message, /preview argument/);
  }
});

test("GraphQL preview follows drafts through publish, unpublish and reset without side effects", { timeout: 10000 }, async (t) => {
  const topics = [];
  const receiver = createServer((incoming, response) => {
    topics.push(incoming.headers["x-contentful-topic"]);
    incoming.resume();
    response.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const { baseURL, previewURL } = await startFoliolet(t, {
    seedDirectory, preview: true,
    webhooks: [{
      name: "changes", url: `http://127.0.0.1:${receiver.address().port}`,
      topics: ["create", "save", "publish", "unpublish"].map((action) => `ContentManagement.Entry.${action}`),
    }],
  });
  const { management } = createClients(baseURL);
  const params = { entryId: "missing" };

  async function check(published, draft) {
    const document = `query State($preview: Boolean!) {
      author(id: "missing", preview: $preview) { name }
      list: authorCollection(where: { sys: { id: "missing" } }, preview: $preview) { total }
      article(id: "second", preview: $preview) { author { name } }
    }`;
    for (const [base, preview, name] of [
      [previewURL, true, draft], [previewURL, false, published], [baseURL, false, published],
    ]) {
      const { data: result, errors } = await query(base, document, { preview });
      const author = name === null ? null : { name };
      assert.deepEqual(result, { author, list: { total: author ? 1 : 0 }, article: { author } });
      if (author) {
        assert.equal(errors, undefined);
      } else {
        assertLinkErrors(errors, [linkError(["article", "author"], "author", "missing")]);
      }
    }
  }

  await check(null, null);
  let author = await management.entry.createWithId({ ...params, contentTypeId: "author" }, {
    fields: { name: { "en-US": "First" } },
  });
  await check(null, "First");
  author = await management.entry.publish(params, author);
  await check("First", "First");
  author.fields.name["en-US"] = "Second";
  author = await management.entry.update(params, author);
  await check("First", "Second");
  author = await management.entry.publish(params, author);
  await check("Second", "Second");
  author = await management.entry.unpublish(params, author);
  await check(null, "Second");

  // Only the Management writes sent events and changed versions.
  assert.equal((await management.entry.get(params)).sys.version, author.sys.version);
  assert.equal((await management.entry.get({ entryId: "draft" })).sys.version, 1);
  const expected = ["create", "publish", "save", "publish", "unpublish"].map((action) => `ContentManagement.Entry.${action}`);
  while (topics.length < expected.length) await new Promise((resolve) => setTimeout(resolve, 10));
  assert.deepEqual(topics, expected);

  const response = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(response.status, 204);
  await check(null, null);
  assert.deepEqual(topics, expected);
});

test("GraphQL preview returns local files with its own address", async (t) => {
  const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/local-files/", import.meta.url));
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const { management } = createClients(baseURL);
  await management.asset.unpublish({ assetId: "card" });
  const { data: { article }, errors } = await query(previewURL, `{
    article(id: "cards") { image { url } draft: image(preview: true) { url } }
  }`);
  assertLinkErrors(errors, [
    linkError(["article", "image"], "image", "card", { linkType: "Asset", linkingEntryId: "cards" }),
  ]);
  assert.equal(article.image, null);
  const address = new URL(article.draft.url);
  assert.equal(address.origin, previewURL.origin);
  assert.equal((await request(previewURL, address.pathname)).status, 200);
});

test("GraphQL returns Rich Text documents with their linked resources", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const { management, delivery } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");
  const document = `query Content($locale: String, $contentLocale: String, $preview: Boolean) {
    article(id: "intro", locale: $locale, preview: $preview) {
      story: content(locale: $contentLocale) {
        json
        links {
          entries {
            inline { sys { id } ... on Author { name } }
            hyperlink { sys { id } ... on Article { title } }
            block { __typename sys { id } ... on Author { name } }
          }
          assets {
            hyperlink { sys { id } title }
            block { sys { id } url }
          }
        }
      }
    }
  }`;
  const broken = (path, linkId, linkType) => linkError(
    ["article", "story", "links", ...path], "content", linkId, { linkType, linkingEntryId: "intro" },
  );
  async function check({ author = null, cover = true } = {}) {
    const result = await query(baseURL, document);
    const errors = [
      ...(author ? [] : [broken(["entries", "block", 1], "missing", "Entry")]),
      ...(cover ? [] : [
        broken(["assets", "hyperlink", 0], "cover", "Asset"), broken(["assets", "block", 0], "cover", "Asset"),
      ]),
    ];
    if (errors.length === 0) {
      assert.equal(result.errors, undefined);
    } else {
      assertLinkErrors(result.errors, errors);
    }

    const { json, links } = result.data.article.story;
    const stored = await delivery.withoutLinkResolution.getEntry("intro");
    assert.deepEqual(json, stored.fields.content);
    assert.deepEqual(links, {
      entries: {
        inline: [{ sys: { id: "writer" }, name: "Ada" }],
        hyperlink: [{ sys: { id: "second" }, title: "Second" }],
        block: [
          { __typename: "Author", sys: { id: "writer" }, name: "Ada" },
          author && { __typename: "Author", sys: { id: "missing" }, name: author },
          { __typename: "Article", sys: { id: "second" } },
        ],
      },
      assets: {
        hyperlink: [cover ? { sys: { id: "cover" }, title: "Cover" } : null],
        block: [cover ? { sys: { id: "cover" }, url: "https://images.example.invalid/cover.png" } : null],
      },
    });
  }

  await check();
  let author = await environment.createEntryWithId("author", "missing", {
    fields: { name: { "en-US": "Grace" } },
  });
  await check();
  // Targets are read from the view that the article was selected from.
  const drafts = await data(previewURL, document, { preview: true });
  assert.deepEqual(drafts.article.story.links.entries.block[1], {
    __typename: "Author", sys: { id: "missing" }, name: "Grace",
  });
  author = await author.publish();
  await check({ author: "Grace" });
  await author.unpublish();
  await (await environment.getAsset("cover")).unpublish();
  await check({ cover: false });
  const response = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(response.status, 204);
  await check();

  const british = await data(baseURL, document, { locale: "en-GB" });
  assert.equal(british.article.story.json.content.length, 1);
  assert.deepEqual(british.article.story.links, {
    entries: {
      inline: [], hyperlink: [],
      block: [{ __typename: "Author", sys: { id: "writer" }, name: "Ada GB" }],
    },
    assets: { hyperlink: [], block: [] },
  });
  const overridden = await query(baseURL, document, { locale: "en-GB", contentLocale: "en-US" });
  assert.equal(overridden.data.article.story.links.entries.inline[0].name, "Ada");

  // Selecting only the document resolves no links and reports no errors.
  const { article, unset } = await data(baseURL, `{
    article(id: "intro") { content { json } }
    unset: article(id: "second") { content { json links { entries { block { sys { id } } } } } }
  }`);
  assert.equal(article.content.json.nodeType, "document");
  assert.deepEqual(unset, { content: null });
  assert.deepEqual(await data(baseURL, `{
    article(id: "intro") { content { links { assets { block { title } } } } }
  }`), { article: { content: { links: { assets: { block: [{ title: "Cover" }] } } } } });

  const types = await data(baseURL, `{
    text: __type(name: "ArticleContent") { ...Fields }
    links: __type(name: "ArticleContentLinks") { ...Fields }
    entries: __type(name: "ArticleContentEntries") { ...Fields }
    assets: __type(name: "ArticleContentAssets") { ...Fields }
  }
  fragment Fields on __Type { fields { name type { kind ofType { kind name ofType { name } } } } }`);
  const list = (name, item) => ({
    name, type: { kind: "NON_NULL", ofType: { kind: "LIST", name: null, ofType: { name: item } } },
  });
  const required = (name, kind, type) => ({
    name, type: { kind: "NON_NULL", ofType: { kind, name: type, ofType: null } },
  });
  assert.deepEqual(types, {
    text: { fields: [required("json", "SCALAR", "JSON"), required("links", "OBJECT", "ArticleContentLinks")] },
    links: { fields: [
      required("entries", "OBJECT", "ArticleContentEntries"), required("assets", "OBJECT", "ArticleContentAssets"),
    ] },
    entries: { fields: [list("inline", "Entry"), list("hyperlink", "Entry"), list("block", "Entry")] },
    assets: { fields: [list("hyperlink", "Asset"), list("block", "Asset")] },
  });
});

test("GraphQL asset URLs resolve local files", async (t) => {
  const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/local-files/", import.meta.url));
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const result = await data(baseURL, `{
    article(id: "cards", locale: "en-GB") { image { url } }
  }`);
  const address = new URL(result.article.image.url);
  const response = await request(baseURL, address.href);
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("Content-Type"), "image/svg+xml");
});
