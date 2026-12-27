import assert from "node:assert/strict";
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

test("GraphQL reports broken links next to the available data", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { management } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");
  const link = (linkType, id) => ({ "en-US": { sys: { type: "Link", linkType, id } } });

  const broken = await environment.createEntryWithId("article", "third", {
    fields: {
      title: { "en-US": "Third" },
      author: link("Entry", "intro"),
      reference: { "en-US": null },
      hero: link("Asset", "banner"),
    },
  });
  await broken.publish();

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
    "author", "body", "content", "featured", "hero", "rank", "reference", "releaseDate", "score", "sys", "title",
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

test("GraphQL returns Rich Text documents with their linked resources", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { management, delivery } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");
  const document = `query Content($locale: String, $contentLocale: String) {
    article(id: "intro", locale: $locale) {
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
