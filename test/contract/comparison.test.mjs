import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:net";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { compareOutcomes, formatDifferences } from "./comparison/comparator.mjs";
import { deliveryToken, managementToken, previewToken, startFakeContentful } from "./comparison/fake-contentful.mjs";
import { assetURLVariables } from "./comparison/groups/asset-urls.mjs";
import {
  deliveryVariable, main, managementVariable, previewVariable, webhookPortVariable, webhookURLVariable,
} from "./comparison/run.mjs";
import { groups, planResources } from "./comparison/scenarios.mjs";

const link = (linkType, id) => ({ sys: { type: "Link", linkType, id } });

const entry = (id, title, sys = {}) => ({
  sys: {
    type: "Entry", id, contentType: link("ContentType", "article"), revision: 1, publishedVersion: 1,
    createdAt: "2024-01-01T00:00:00.520Z", updatedAt: "2024-01-01T00:00:00.500Z", ...sys,
  },
  fields: { title },
  metadata: { tags: [], concepts: [] },
});

const page = (...items) => ({
  status: 200, mediaType: "application/json",
  body: { sys: { type: "Array" }, total: items.length, skip: 0, limit: 100, items },
});

test("comparator accepts outcomes that differ only in variable values", () => {
  const remote = page(
    entry("a", "Alpha", {
      createdAt: "2026-05-04T03:02:01.000Z", updatedAt: "2026-05-04T03:02:02.000Z",
      createdBy: link("User", "account"), automationTags: [], urn: "crn:contentful:::content:synthetic",
    }),
    entry("b", "Bravo"),
  );
  assert.deepEqual(compareOutcomes(page(entry("a", "Alpha"), entry("b", "Bravo")), remote), []);
  assert.deepEqual(compareOutcomes(
    { status: 404, mediaType: "application/json", error: "NotFound" },
    { status: 404, mediaType: "application/json", error: "NotFound" },
  ), []);
});

test("comparator reports each meaningful difference by its path", () => {
  const local = page(entry("a", "Alpha"), entry("b", "Bravo"));
  const cases = [
    ["order", page(entry("b", "Bravo"), entry("a", "Alpha")),
      { path: "body.items order", local: '["a", "b"]', remote: '["b", "a"]' }],
    ["field value", page(entry("a", "Bravo"), entry("b", "Bravo")),
      { path: "body.items[a].fields.title", local: '"Alpha"', remote: '"Bravo"' }],
    ["version", page(entry("a", "Alpha", { publishedVersion: 3 }), entry("b", "Bravo")),
      { path: "body.items[a].sys.publishedVersion", local: "1", remote: "3" }],
    ["missing timestamp", page(entry("a", "Alpha", { updatedAt: undefined }), entry("b", "Bravo")),
      { path: "body.items[a].sys.updatedAt", local: '"<timestamp>"', remote: "absent" }],
    ["missing metadata", page({ ...entry("a", "Alpha"), metadata: undefined }, entry("b", "Bravo")),
      { path: "body.items[a].metadata", local: "<object>", remote: "absent" }],
    ["media type", { ...local, mediaType: "text/html" },
      { path: "mediaType", local: '"application/json"', remote: "<other string>" }],
    ["status", { status: 400, mediaType: "application/json", error: "InvalidQuery" },
      { path: "outcome", local: "200", remote: "400 InvalidQuery" }],
  ];
  for (const [name, remote, difference] of cases) {
    assert.deepEqual(compareOutcomes(local, remote), [difference], name);
  }
  assert.deepEqual(compareOutcomes({ status: 404, error: "NotFound" }, { status: 404, error: "BadRequest" }), [
    { path: "outcome", local: "404 NotFound", remote: "404 BadRequest" },
  ]);
});

test("comparator flags malformed sys timestamps even when both sides have the same format", () => {
  const graph = (publishedAt) => ({
    status: 200, errors: [], body: { data: { entry: { sys: { publishedAt } } } },
  });
  const valid = graph("2026-01-01T00:00:00.500Z");
  for (const stamp of ["2026-01-01T00:00:00Z", "2026-01-01T00:00:00.52Z",
    "2026-01-01T00:00:00.5201Z", "2026-01-01T00:00:00.520+00:00"]) {
    const invalid = graph(stamp);
    assert.deepEqual(compareOutcomes(valid, invalid), [{
      path: "body.data.entry.sys.publishedAt", local: '"<timestamp>"', remote: "<invalid sys timestamp>",
    }]);
    assert.equal(compareOutcomes(invalid, invalid).length, 1);
  }
});

test("comparator leaves field values alone and keeps unknown remote values out of the report", () => {
  const dated = (value) => ({ status: 200, body: { sys: { id: "a" }, fields: { updatedAt: value } } });
  const [difference] = compareOutcomes(dated("2024-01-01T00:00:00Z"), dated("2025-01-01T00:00:00Z"));
  assert.equal(difference.path, "body.fields.updatedAt");

  const local = { status: 200, body: entry("a", "Alpha") };
  const remote = { status: 200, body: {
    ...entry("a", "private text", { archivedBy: link("User", "private account") }),
    metadata: { tags: [link("Tag", "private tag")], concepts: [] },
  } };
  const report = formatDifferences({ view: "raw", name: "example", differences: compareOutcomes(local, remote) });
  assert.equal(report, [
    "MISMATCH raw: example",
    "  body.fields.title", '    Foliolet:   "Alpha"', "    Contentful: <other string>",
    "  body.metadata.tags order", "    Foliolet:   []", "    Contentful: [<other string>]",
    "  body.sys.archivedBy", "    Foliolet:   absent", "    Contentful: <object>",
  ].join("\n"));
  const reused = compareOutcomes(local, { status: 200, body: entry("a", "Bravo") }, ["Bravo"]);
  assert.equal(reused[0].remote, '"Bravo"');
});

test("comparator matches problems and GraphQL errors by position, not by message", () => {
  const problem = (name, path, rest) => ({ name, path: ["fields", ...path], details: "Local details", ...rest });
  const rejected = (...problems) => ({ status: 422, mediaType: "application/json", error: "ValidationFailed", problems });
  const size = problem("size", ["tags", "en-US"], { max: 2 });
  const choice = problem("in", ["tags", "en-US", 1], { expected: ["go", "web"] });
  const known = ["fields", "tags", "en-US"];
  assert.deepEqual(compareOutcomes(rejected(size, choice), rejected(
    { ...choice, details: "Other details", value: "private" }, { ...size, details: "Other details", value: ["private"] },
  ), known), []);
  assert.deepEqual(compareOutcomes(rejected(size, choice), rejected(
    { ...size, max: 3 }, { ...choice, path: ["fields", "private field"] },
  ), known), [
    { path: "problems.fields.<other string> (in)", local: "absent", remote: "<object>" },
    { path: "problems.fields.tags.en-US (size).max", local: "2", remote: "3" },
    { path: "problems.fields.tags.en-US.1 (in)", local: "<object>", remote: "absent" },
  ]);
  assert.deepEqual(compareOutcomes(rejected(size), { ...rejected(), problems: undefined }, known), [
    { path: "problems.fields.tags.en-US (size)", local: "<object>", remote: "absent" },
  ]);

  const failed = (data, ...errors) => ({ status: 200, mediaType: "application/json", body: { data }, errors });
  const unresolved = { message: "Local message", path: ["entry", "related"], locations: [{ line: 2, column: 3 }] };
  const coded = (error, code) => ({ ...error, message: "private message", extensions: { contentful: { code } } });
  const data = { entry: { title: "Alpha", related: null } };
  assert.deepEqual(compareOutcomes(
    failed(data, unresolved, { path: ["other"] }), failed(data, { path: ["other"] }, { ...unresolved, message: "Other" }),
  ), []);
  assert.deepEqual(compareOutcomes(failed(data, unresolved), failed(
    { entry: { title: "Alpha", related: { title: "private title" } } }, coded(unresolved, "UNRESOLVABLE_LINK"),
  )), [
    { path: "errors[0].code", local: "absent", remote: '"UNRESOLVABLE_LINK"' },
    { path: "body.data.entry.related", local: "null", remote: "<object>" },
  ]);
  assert.deepEqual(compareOutcomes(failed(data), { ...failed(undefined, coded({}, "a private code")), status: 400 }), [
    { path: "outcome", local: "200", remote: "400" },
    { path: "errors.length", local: "0", remote: "1" },
    { path: "body.data", local: "<object>", remote: "absent" },
  ]);
});

test("comparator normalizes linked entries but keeps their values", () => {
  const linked = (title, sys) => ({
    ...page({ ...entry("a", "Alpha"), fields: { related: entry("b", title, sys) } }),
  });
  const later = { createdAt: "2026-05-04T03:02:01.000Z", updatedAt: "2026-05-04T03:02:02.000Z", createdBy: link("User", "a") };
  assert.deepEqual(compareOutcomes(linked("Bravo"), linked("Bravo", later)), []);
  assert.deepEqual(compareOutcomes(linked("Bravo"), linked("Alpha", later)), [
    { path: "body.items[a].fields.related.fields.title", local: '"Bravo"', remote: "<other string>" },
  ]);
  const localized = (sys) => page({ ...entry("a", "Alpha"), fields: { related: { "en-US": entry("b", "Bravo", sys) } } });
  assert.deepEqual(compareOutcomes(localized(), localized(later)), []);
  const included = (...entries) => {
    const outcome = page(entry("a", "Alpha"));
    return { ...outcome, body: { ...outcome.body, includes: { Entry: entries } } };
  };
  assert.deepEqual(compareOutcomes(
    included(entry("b", "Bravo"), entry("c", "Charlie")),
    included(entry("c", "Charlie", later), entry("b", "Bravo", later)),
  ), []);
});

const run = "foliolet-compare-0123456789abcdef";
const scope = { space: "synthetic", environment: "disposable" };
const english = {
  code: "en-US", name: "English", default: true, fallbackCode: null, optional: false,
  contentDeliveryApi: true, contentManagementApi: true,
};
const german = { ...english, code: "de", name: "German", default: false, fallbackCode: "en-US" };
const japanese = { ...german, code: "ja", name: "Japanese", optional: true };
const plan = { defaultLocale: english.code, fallbackLocale: german.code };
const timing = { settleAfterWrite: 200, settle: 0, interval: 5, pause: 1 };

const fixtureURL = (space, id) => `//images.ctfassets.net/${space}/${id}/synthetic-token/card.png`;
const imageFixtures = {
  published: fixtureURL(scope.space, "published-card"),
  draft: fixtureURL(scope.space, "draft-card"),
  foreign: fixtureURL("other-space", "foreign-card"),
};
const imageAssets = ["published", "draft"].map((status) => ({
  id: `${status}-card`, status,
  fields: {
    title: { "en-US": "Synthetic card" },
    file: { "en-US": { url: imageFixtures[status], contentType: "image/png", fileName: "card.png" } },
  },
}));

/** Without scenarios, the command line and the variables are those of a run before the groups existed. */
async function compareWithFake(t, { scenarios, ...options } = {}, { env = {}, ...overrides } = {}) {
  const needsAssets = scenarios?.includes("asset-urls");
  const locales = [english, german, ...(scenarios?.includes("search") ? [japanese] : [])];
  const contentful = await startFakeContentful(t, {
    ...scope, locales, contentTypes: planResources(run, plan, scenarios).contentTypes,
    ...(needsAssets && { assets: imageAssets }), ...options,
  });
  const initialLocales = [...contentful.state.locales];
  const initialAssets = needsAssets ? await contentful.listAssets() : [];
  const port = scenarios?.includes("webhooks") ? await findPort() : undefined;
  const lines = [];
  const code = await main({
    args: [
      `--allow-remote-writes=${scope.space}/${scope.environment}`,
      ...(scenarios ? [`--scenarios=${scenarios}`] : []),
    ],
    env: {
      [managementVariable]: managementToken, [deliveryVariable]: deliveryToken,
      ...(scenarios?.some((name) => groups.get(name).needsPreview) && { [previewVariable]: previewToken }),
      ...(port && {
        [webhookURLVariable]: `http://127.0.0.1:${port}/synthetic-tunnel`, [webhookPortVariable]: String(port),
      }),
      ...(needsAssets && Object.fromEntries(Object.entries(assetURLVariables).map(
        ([name, variable]) => [variable, imageFixtures[name]],
      ))),
      FOLIOLET_BIN: process.env.FOLIOLET_BIN, ...env,
    },
    endpoints: contentful.endpoints, print: (text) => lines.push(text), run, timing, ...overrides,
  });
  const output = lines.join("\n");
  for (const secret of [
    managementToken, deliveryToken, previewToken, "synthetic-tunnel", "Bearer", "synthetic-account",
    "synthetic-request", "private", ...Object.values(imageFixtures),
  ]) {
    assert.ok(!output.includes(secret), `the output does not contain ${secret}`);
  }
  return { ...contentful, code, output, initialAssets, initialLocales };
}

async function findPort() {
  const server = createServer().listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address();
  server.close();
  await once(server, "close");
  return port;
}

async function assertCleaned({ state, listEntries, listAssets, initialAssets, initialLocales }) {
  assert.deepEqual(await listEntries(), []);
  assert.deepEqual(await listAssets(), initialAssets);
  assert.equal(state.contentTypes.size, 0);
  assert.equal(state.webhooks.size, 0);
  assert.deepEqual(state.locales, initialLocales);
}

test("matching services pass and leave nothing behind", async (t) => {
  const result = await compareWithFake(t);
  assert.match(result.output, /^Run \S+\nCompared (\d+) raw responses and \1 SDK results: 0 mismatches$/);
  assert.equal(result.code, 0);
  assert.ok(result.state.writes.every((write) => write.includes(run)), "every write names a resource of the run");
  await assertCleaned(result);
});

test("a missing fallback locale exists only during the run", async (t) => {
  const created = { ...english, code: "en-GB", default: false, fallbackCode: "en-US", optional: true };
  const french = { ...german, code: "fr", fallbackCode: null };
  const result = await compareWithFake(t, {
    locales: [english, french], seedLocales: [english, french, created],
  });
  assert.equal(result.code, 0, result.output);
  assert.ok(result.state.writes.some((write) => write === "POST /spaces/synthetic/environments/disposable/locales"));
  await assertCleaned(result);
  assert.deepEqual(result.state.locales.map(({ code }) => code), ["en-US", "fr"]);
});

test("different behavior fails with a focused report for each view", async (t) => {
  const result = await compareWithFake(t, {
    change({ token, search }, response) {
      const query = new URLSearchParams(search);
      if (token === deliveryToken && query.get("limit") === "2" && query.get("skip") === "2") {
        return { ...response, body: { ...response.body, items: response.body.items.toReversed() } };
      }
      if (query.get("skip") === "-1") return { ...response, status: 422 };
      return response;
    },
  });
  assert.equal(result.code, 1);
  const reports = result.output.split("\n").filter((line) => !/^(Run|Compared) /.test(line));
  assert.deepEqual(reports, ["raw", "sdk"].flatMap((view) => [
    `MISMATCH ${view}: list, second page in default order`,
    "  body.items order",
    `    Foliolet:   ["${run}-${view}-alpha", "${run}-${view}-charlie"]`,
    `    Contentful: ["${run}-${view}-charlie", "${run}-${view}-alpha"]`,
    `MISMATCH ${view}: list, negative skip`,
    "  outcome", "    Foliolet:   400 InvalidQuery", "    Contentful: 422 InvalidQuery",
  ]));
  await assertCleaned(result);
});

test("delayed publications, rate limits, and failed reads are not mismatches", async (t) => {
  let remaining = 3;
  const seen = new Set();
  const result = await compareWithFake(t, {
    change({ method, path, token, search }, response) {
      const key = `${method} ${path}${search}`;
      if (token === deliveryToken && path.endsWith("/entries") && remaining > 0) {
        remaining--;
        return { ...response, body: { ...response.body, total: 0, items: [] } };
      }
      if (method === "GET" && !seen.has(key)) {
        seen.add(key);
        return { status: seen.size % 2 ? 429 : 502, body: { sys: { type: "Error", id: "RateLimitExceeded" } } };
      }
      return response;
    },
  });
  assert.equal(result.code, 0, result.output);
});

test("a failed or interrupted run deletes what it created", async (t) => {
  await t.test("server error", async (t) => {
    const result = await compareWithFake(t, {
      change: ({ method, path }, response) => (
        method === "PUT" && path.endsWith("-raw-charlie/published") ? { status: 500, body: {} } : response
      ),
    });
    assert.equal(result.code, 2);
    assert.match(result.output, /Contentful could not complete a request \(500\)\.$/);
    await assertCleaned(result);
  });
  await t.test("signal", async (t) => {
    const controller = new AbortController();
    const result = await compareWithFake(t, {
      change({ method, path }, response) {
        if (method === "PUT" && path.endsWith("-raw-bravo")) controller.abort();
        return response;
      },
    }, { signal: controller.signal });
    assert.equal(result.code, 2);
    assert.match(result.output, /The comparison was interrupted\.$/);
    assert.ok(result.state.writes.length > 0);
    await assertCleaned(result);
  });
  await t.test("incomplete cleanup", async (t) => {
    const result = await compareWithFake(t, {
      change: ({ method, path }, response) => (
        method === "GET" && path.endsWith(`content_types/${run}-sdk`) ? { status: 500, body: {} } : response
      ),
    });
    assert.equal(result.code, 2);
    assert.match(result.output, new RegExp(`Could not delete content type ${run}-sdk\\. Delete it by hand\\.$`));
  });
});

const additional = [...groups.keys()].filter((name) => name !== "entries");

test("each scenario group passes on its own and leaves nothing behind", async (t) => {
  for (const name of additional) {
    await t.test(name, async (t) => {
      const result = await compareWithFake(t, { scenarios: [name] });
      assert.match(result.output, /^Run \S+\nCompared [^\n]+: 0 mismatches$/);
      assert.equal(result.code, 0);
      assert.ok(result.state.writes.every((write) => write.includes(`${run}-${name}-`) ||
        (name === "webhooks" && write.endsWith(`/spaces/synthetic/webhook_definitions/${run}`))), "every write names a resource of the group");
      await assertCleaned(result);
    });
  }
});

test("all scenario groups run together", async (t) => {
  const result = await compareWithFake(t, { scenarios: [...groups.keys()] });
  assert.equal(result.code, 0, result.output);
  assert.match(result.output, /^Run \S+\nCompared \d+ raw responses, \d+ SDK results, and \d+ Webhook deliveries: 0 mismatches$/);
  await assertCleaned(result);
});

const reportsOf = (output) => output.split("\n").filter((line) => line.startsWith("MISMATCH "));

test("Japanese search compares published and edited results on both read APIs", async (t) => {
  const responses = new Map();
  const edited = new Set();
  const result = await compareWithFake(t, {
    scenarios: ["search"],
    change({ method, path, headers, token, search }, response) {
      if (method === "PUT" && path.endsWith("-article") && !headers["x-contentful-content-type"]) {
        edited.add(path.split("/").at(-1));
      }
      const options = new URLSearchParams(search);
      const type = options.get("content_type");
      if (path.endsWith("/entries") && type && token !== managementToken) {
        const phase = edited.has(`${type}-article`) ? "edited" : "published";
        responses.set(JSON.stringify([type, token, phase, options.get("query")]), {
          locale: options.get("locale"), total: response.body.total,
          ids: response.body.items?.map(({ sys }) => sys.id),
          status: response.status, error: response.status >= 400 ? response.body.sys.id : undefined,
        });
      }
      return response;
    },
  });
  assert.equal(result.code, 0, result.output);
  for (const view of ["raw", "sdk"]) {
    const type = `${run}-search-${view}`;
    const article = `${type}-article`;
    for (const token of [deliveryToken, previewToken]) {
      const outcome = (phase, query) => responses.get(JSON.stringify([type, token, phase, query]));
      const matches = (ids) => ({ locale: "ja", status: 200, total: ids.length, ids, error: undefined });
      assert.deepEqual(outcome("published", null), matches([article, `${type}-body`, `${type}-location`]));
      for (const query of ["石畳", "京都 石畳", "日本 石畳", "京都 小さな"]) {
        assert.deepEqual(outcome("published", query), matches([article]));
      }
      assert.deepEqual(outcome("published", "京都 トースト"), matches([]));
      assert.deepEqual(outcome("published", "京"), {
        locale: "ja", status: 400, error: "InvalidQuery", total: undefined, ids: undefined,
      });
      const preview = token === previewToken;
      assert.deepEqual(outcome("edited", "京都 小さな"), matches(preview ? [] : [article]));
      assert.deepEqual(outcome("edited", "京都 トースト"), matches(preview ? [article] : []));
    }
  }
  await assertCleaned(result);
});

test("Japanese search deletes a temporary locale after success and a partial run", async (t) => {
  for (const fail of [false, true]) {
    await t.test(fail ? "a publication fails" : "the run completes", async (t) => {
      const result = await compareWithFake(t, {
        scenarios: ["search"], locales: [english], seedLocales: [english, japanese],
        change({ method, path }, response) {
          return fail && method === "PUT" && path.endsWith("-article/published")
            ? { status: 500, body: {} } : response;
        },
      });
      assert.equal(result.code, fail ? 2 : 0, result.output);
      const localePath = "/spaces/synthetic/environments/disposable/locales";
      assert.deepEqual(result.state.writes.filter((write) => write.includes(localePath)), [
        `POST ${localePath}`, `DELETE ${localePath}/created-1`,
      ]);
      await assertCleaned(result);
    });
  }
});

test("each scenario group reports different behavior", async (t) => {
  const quiet = { ...timing, settle: 100 };
  const cases = {
    "Japanese search differs in IDs, totals, and error codes": ["search", {
      change({ token, search }, response) {
        const options = new URLSearchParams(search);
        if (token !== previewToken) return response;
        if (options.get("query") === "石畳") {
          return { ...response, body: { ...response.body, items: [], total: 0 } };
        }
        if (options.get("query") === "京") {
          return { ...response, body: { sys: { type: "Error", id: "BadRequest" } } };
        }
        return response;
      },
    }, ["raw", "sdk"].flatMap((view) => [
      `${view}: search, preview, published, punctuation boundary (石畳)`,
      `${view}: search, preview, published, one-character query (京)`,
    ]), /body\.items order[\s\S]+body\.total[\s\S]+400 InvalidQuery[\s\S]+400 BadRequest/],
    "the second Preview page returns entries in the wrong order": ["ordering", {
      change({ token, path, search }, response) {
        const query = new URLSearchParams(search);
        if (token !== previewToken || !path.endsWith("/entries") ||
          query.get("order") !== "-sys.id" || query.get("skip") !== "2") return response;
        return { ...response, body: { ...response.body, items: response.body.items.toReversed() } };
      },
    }, ["raw: ordering, preview, -sys.id, offset 2"], /body\.items order/],
    "preview serves the publication": ["preview", {
      change({ token, path }, response) {
        if (token !== previewToken || !path.endsWith("-alpha") || !response.body.fields) return response;
        return { ...response, body: { ...response.body, fields: { ...response.body.fields, rank: 1 } } };
      },
    }, [
      "raw: preview, Preview entry after an edit",
      "raw: preview, Preview entry after publishing the edit",
      "raw: preview, Preview entry after unpublishing",
    ], /body\.fields\.rank\n {4}Foliolet: {3}2\n {4}Contentful: 1/],
    "sync leaves out deletions": ["sync", {
      change({ path }, response) {
        if (!path.endsWith("/sync") || !response.body.items) return response;
        const items = response.body.items.filter(({ sys }) => sys.type !== "DeletedEntry");
        return { ...response, body: { ...response.body, items } };
      },
    }, ["raw", "sdk"].flatMap((view) => [
      `${view}: sync, delta after unpublishing one entry and publishing another`,
      `${view}: sync, delta without changes`,
      `${view}: sync, delta after the recovery`,
    ]), /body\.items order/],
    "sync rejects a token differently": ["sync", {
      change: ({ search }, response) => (
        search.includes("invalid") ? { ...response, status: 404, body: { sys: { type: "Error", id: "NotFound" } } } : response
      ),
    }, ["raw: sync, invalid token", "sdk: sync, invalid token"], /400 InvalidQuery\n {4}Contentful: 404 NotFound/],
    "sync ignores the page limit": ["sync", {
      async change({ path, search }, response) {
        if (!path.endsWith("/sync") || !search.includes("limit=2")) return response;
        return { ...response, body: { ...response.body, items: [...response.body.items, ...response.body.items] } };
      },
    }, ["raw: sync, initial, several pages of one content type"], /paging\.withinLimit\n {4}Foliolet: {3}true\n {4}Contentful: false/],
    "graphql reports unresolved links": ["graphql", {
      change({ path, body }, response) {
        if (!path.startsWith("/content/") || body.variables?.id !== `${run}-graphql-raw-charlie`) return response;
        if (response.body.data.entry?.related !== null) return response;
        return { ...response, body: { ...response.body, errors: [...(response.body.errors ?? []), {
          message: "private message", path: ["entry", "related"], extensions: { contentful: { code: "OTHER_CODE" } },
        }] } };
      },
    }, ["raw: graphql, entry with an unresolved link"], /errors\.length\n {4}Foliolet: {3}\d\n {4}Contentful: \d/],
    "graphql returns other data": ["graphql", {
      change({ path, body }, response) {
        if (!path.startsWith("/content/") || !body.query.includes("query Page")) return response;
        if (!response.body.data) return response;
        const { entries } = response.body.data;
        return { ...response, body: { data: { entries: { ...entries, total: 7 } } } };
      },
    }, ["raw: graphql, list, filter and paging"], /body\.data\.entries\.total\n {4}Foliolet: {3}2\n {4}Contentful: 7/],
    "validation names other paths": ["validation", {
      change({ method }, response) {
        const problems = response.body?.details?.errors;
        if (method !== "PUT" || !problems || response.body.sys.id !== "ValidationFailed") return response;
        const errors = problems.map(({ path, ...rest }) => ({ ...rest, path: path.slice(0, 2) }));
        return { ...response, body: { ...response.body, details: { errors } } };
      },
    }, ["raw", "sdk"].flatMap((view) => [
      `${view}: validation, publish values outside the limits`,
      `${view}: validation, publish without a required value`,
    ]), /problems\.fields\.rank \(range\)\n {4}Foliolet: {3}absent\n {4}Contentful: <object>/],
    "validation loses the snapshot": ["validation", {
      change: (() => {
        let rejected = false;
        return ({ method, path, token }, response) => {
          if (method === "PUT") rejected = response.body.sys.id === "ValidationFailed";
          return rejected && token === deliveryToken && path.endsWith("-alpha")
            ? { status: 404, body: { sys: { type: "Error", id: "NotFound" } } } : response;
        };
      })(),
    }, [
      "raw: validation, snapshot after values outside the limits",
      "raw: validation, snapshot after a missing required value",
    ], /outcome\n {4}Foliolet: {3}200\n {4}Contentful: 404 NotFound/],
    "validation counts versions differently": ["validation", {
      change({ method, token }, response) {
        const { sys, fields } = response.body ?? {};
        if (method !== "GET" || token !== managementToken || sys?.publishedVersion !== sys?.version - 1 ||
          fields?.title?.["en-US"] !== "Alpha corrected") return response;
        return { ...response, body: { ...response.body, sys: { ...sys, version: sys.version + 1 } } };
      },
    }, [
      "raw: validation, draft after the corrected publication",
      "sdk: validation, draft after the corrected publication",
    ], /body\.sys\.version\n/],
    "defaults fill in single locales": ["defaults", {
      change({ method, path }, response) {
        const title = response.body?.fields?.title;
        if (method !== "PUT" || !path.endsWith("-bravo") || !title) return response;
        const fields = { ...response.body.fields, title: { ...title, de: "Untitled translated" } };
        return { ...response, body: { ...response.body, fields } };
      },
    }, ["raw", "sdk"].map((view) => `${view}: defaults, create with only the default locale`),
    /body\.fields\.title\.de\n {4}Foliolet: {3}absent\n {4}Contentful: "Untitled translated"/],
    "webhooks differ in topic, payload, and number": ["webhooks", {
      async relay({ headers, body }, deliver) {
        const topic = headers["x-contentful-topic"];
        if (topic.endsWith(".delete")) return;
        if (topic.endsWith(".unpublish")) body = { ...body, sys: { ...body.sys, type: "Entry" } };
        if (topic.endsWith(".save")) headers = { ...headers, "x-contentful-topic": "ContentManagement.Entry.auto_save" };
        await deliver({ headers, body });
        if (topic.endsWith(".create")) await deliver({ headers: { ...headers, "x-contentful-idempotency-key": body.sys.id }, body });
      },
    }, [
      "webhook: webhooks, delivery, save alpha", "webhook: webhooks, delivery, unpublish alpha",
      "webhook: webhooks, delivery, delete alpha", "webhook: webhooks, delivery, create alpha (2)",
      "webhook: webhooks, delivery, auto_save alpha", "webhook: webhooks, delivery, create bravo (2)",
    ], /outcome\n {4}Foliolet: {3}delivered\n {4}Contentful: not delivered/],
  };
  for (const [name, [scenario, options, expected, detail]] of Object.entries(cases)) {
    await t.test(name, async (t) => {
      const result = await compareWithFake(t, { scenarios: [scenario], ...options }, { timing: quiet });
      assert.deepEqual(reportsOf(result.output).sort(), expected.map((report) => `MISMATCH ${report}`).sort());
      assert.match(result.output, detail);
      assert.equal(result.code, 1);
      await assertCleaned(result);
    });
  }
});

test("the asset URL comparison reports a URL-only include in both views", async (t) => {
  const result = await compareWithFake(t, {
    scenarios: ["asset-urls"],
    change({ path, search, token }, response) {
      const { body } = response;
      if (!path.endsWith("/entries") || token !== deliveryToken ||
        new URLSearchParams(search).get("include") !== "1" ||
        body?.items?.[0]?.fields?.text !== `![Card](${imageFixtures.published})`) return response;
      return {
        ...response,
        body: {
          ...body,
          includes: { Asset: [{
            sys: { type: "Asset", id: "published-card", space: link("Space", scope.space) },
            fields: { file: { url: imageFixtures.published } },
          }] },
        },
      };
    },
  });
  assert.equal(result.code, 1, result.output);
  assert.deepEqual(reportsOf(result.output), ["raw", "sdk"].map(
    (view) => `MISMATCH ${view}: asset-urls, text image, scheme-relative, include=1`,
  ));
  assert.match(result.output, /body\.referencedAssetIncluded\n {4}Foliolet: {3}false\n {4}Contentful: true/);
  await assertCleaned(result);
});

test("asset URL fixtures are checked before remote writes", async (t) => {
  const result = await compareWithFake(t, { scenarios: ["asset-urls"] }, {
    env: { [assetURLVariables.draft]: fixtureURL(scope.space, "missing-card") },
  });
  assert.equal(result.code, 2, result.output);
  assert.match(result.output, /The draft image fixture does not match its URL or publication state/);
  assert.deepEqual(result.state.writes, []);
});

test("a synchronization ignores unrelated content, also with cyclic links", async (t) => {
  const unrelated = [["private-a", "private-b"], ["private-b", "private-a"]].map(([id, target]) => ({
    ...entry(id, "private text"), fields: { related: { "en-US": link("Entry", target) } },
  }));
  let added = 0;
  const result = await compareWithFake(t, {
    scenarios: ["sync"],
    change({ path, search }, response) {
      if (!path.endsWith("/sync") || !search.includes("limit=1000")) return response;
      added++;
      return { ...response, body: { ...response.body, items: [...unrelated, ...response.body.items] } };
    },
  });
  assert.equal(result.code, 0, result.output);
  assert.ok(added > 0);
  await assertCleaned(result);
});

test("Webhook deliveries can be late, repeated, out of order, or unrelated", async (t) => {
  const held = [];
  const result = await compareWithFake(t, {
    scenarios: ["webhooks"],
    async relay(event, deliver) {
      const unrelated = { ...event.body, sys: { ...event.body.sys, id: "private-entry" } };
      await deliver({ headers: { ...event.headers, "x-contentful-idempotency-key": "private" }, body: unrelated });
      held.push(event);
      if (held.length < 7) return;
      await delay(30);
      for (const late of held.toReversed()) {
        await deliver(late);
        await deliver(late);
      }
    },
  }, { timing: { ...timing, settleAfterWrite: 5000 } });
  assert.equal(result.code, 0, result.output);
  await assertCleaned(result);
});

test("each scenario group deletes its resources after a failure or an interruption", async (t) => {
  const isEntryPublication = ({ method, path }) => (
    method === "PUT" && /\/entries\/[^/]+\/published$/.test(path)
  );
  for (const name of additional) {
    await t.test(`${name}, server error`, async (t) => {
      const result = await compareWithFake(t, {
        scenarios: [name],
        change: (request, response) => (isEntryPublication(request) ? { status: 500, body: {} } : response),
      });
      assert.equal(result.code, 2);
      assert.match(result.output, /Contentful could not complete a request \(500\)\.$/);
      await assertCleaned(result);
    });
    await t.test(`${name}, signal`, async (t) => {
      const controller = new AbortController();
      const result = await compareWithFake(t, {
        scenarios: [name],
        change(request, response) {
          if (isEntryPublication(request)) controller.abort();
          return response;
        },
      }, { signal: controller.signal });
      assert.equal(result.code, 2);
      assert.match(result.output, /The comparison was interrupted\.$/);
      await assertCleaned(result);
    });
  }
  await t.test("webhooks, incomplete cleanup", async (t) => {
    const result = await compareWithFake(t, {
      scenarios: ["webhooks"],
      change: ({ method, path }, response) => (
        method === "DELETE" && path.includes("/webhook_definitions/") ? { status: 500, body: {} } : response
      ),
    });
    assert.equal(result.code, 2);
    assert.match(result.output, new RegExp(`Could not delete Webhook ${run}\\. Delete it by hand\\.$`));
  });
});

test("remote writes need permission and a suitable environment", async (t) => {
  await t.test("options and variables", async () => {
    const variables = { [managementVariable]: managementToken, [deliveryVariable]: deliveryToken, FOLIOLET_BIN: "foliolet" };
    const args = ["--allow-remote-writes=synthetic/disposable"];
    const unreachable = new URL("http://127.0.0.1:1");
    for (const [options, message] of [
      [{ args: [], env: variables }, /^Remote writes need explicit permission/],
      [{ args: ["--allow-remote-writes=disposable"], env: variables }, /^Remote writes need explicit permission/],
      [{ args: ["--allow-remote-writes=synthetic/.."], env: variables }, /^Remote writes need explicit permission/],
      [{ args: [...args, "--unknown"], env: variables }, /^Unknown or incomplete option/],
      [{ args: [...args, "--scenarios=entries,other"], env: variables }, /^Unknown scenario group/],
      [{ args: [...args, "--scenarios="], env: variables }, /^Unknown scenario group/],
      [{ args: [...args, "--scenarios=preview"], env: variables }, new RegExp(`^Set ${previewVariable}\\.$`)],
      [{ args: [...args, "--scenarios=search"], env: variables }, new RegExp(`^Set ${previewVariable}\\.$`)],
      [{ args: [...args, "--scenarios=webhooks"], env: variables }, new RegExp(`^Set ${webhookURLVariable}\\.$`)],
      ...[
        [{ [webhookURLVariable]: "https://receiver.example" }, `^Set ${webhookPortVariable}\\.$`],
        [{ [webhookURLVariable]: "https://user:private@receiver.example", [webhookPortVariable]: "9000" }, "must be an HTTP URL"],
        [{ [webhookURLVariable]: "https://receiver.example", [webhookPortVariable]: "0" }, "must be a port number"],
      ].map(([receiver, message]) => [
        { args: [...args, "--scenarios=webhooks"], env: { ...variables, ...receiver } }, new RegExp(message),
      ]),
      ...Object.keys(variables).map((name) => [
        { args, env: { ...variables, [name]: undefined } }, new RegExp(`^Set ${name}\\.$`),
      ]),
    ]) {
      const lines = [];
      const code = await main({
        ...options, print: (text) => lines.push(text), timing,
        endpoints: { managementURL: unreachable, deliveryURL: unreachable },
      });
      assert.equal(code, 2);
      assert.match(lines.join("\n"), message);
    }
  });

  for (const [name, options, overrides, message] of [
    ["alias target", { environmentSys: { aliases: [link("Environment", "master")] } }, {}, /^Refusing to write/],
    ["alias", { environmentSys: { aliasedEnvironment: link("Environment", "release") } }, {}, /^Refusing to write/],
    ["master", { environment: "master" }, { args: ["--allow-remote-writes=synthetic/master"] }, /^Refusing to write/],
    ["rejected token", {}, { env: { [deliveryVariable]: "other-token" } },
      /denied access to an operation \(401\)\.$/],
    ["rejected preview token", { scenarios: ["preview"] }, { env: { [previewVariable]: "other-token" } },
      /denied access to an operation \(401\)\.$/],
    ["unreachable receiver", { scenarios: ["webhooks"] }, { env: { [webhookURLVariable]: "http://127.0.0.1:1" } },
      /^The Webhook receiver URL did not forward a test request to port \d+\.$/],
  ]) {
    await t.test(name, async (t) => {
      const result = await compareWithFake(t, options, overrides);
      assert.equal(result.code, 2);
      assert.match(result.output, message);
      assert.deepEqual(result.state.writes, []);
    });
  }
});
