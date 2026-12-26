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
  assert.deepEqual(await response.json(), {
    data: { article: { title: "Second", author: null, reference: null } },
  });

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
    "author", "body", "featured", "hero", "rank", "reference", "releaseDate", "score", "sys", "title",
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
    const result = await data(baseURL, `query State($id: String!) {
      author(id: $id) { name }
      authorCollection(where: { sys: { id: $id } }) { total items { name } }
      article(id: "second") { author { name } }
    }`, { id: "missing" });
    const names = expected === null ? [] : [{ name: expected }];
    const author = names[0] ?? null;
    assert.deepEqual(result, {
      author, authorCollection: { total: names.length, items: names }, article: { author },
    });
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
