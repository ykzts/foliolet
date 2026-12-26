import assert from "node:assert/strict";
import { test } from "node:test";
import { compareOutcomes, formatDifferences } from "./comparison/comparator.mjs";
import { deliveryToken, managementToken, startFakeContentful } from "./comparison/fake-contentful.mjs";
import { deliveryVariable, main, managementVariable } from "./comparison/run.mjs";
import { planResources } from "./comparison/scenarios.mjs";

const link = (linkType, id) => ({ sys: { type: "Link", linkType, id } });

const entry = (id, title, sys = {}) => ({
  sys: {
    type: "Entry", id, contentType: link("ContentType", "article"), revision: 1, publishedVersion: 1,
    createdAt: "2024-01-01T00:00:00Z", updatedAt: "2024-01-01T00:00:00.123456789Z", ...sys,
  },
  fields: { title },
});

const page = (...items) => ({
  status: 200, mediaType: "application/json",
  body: { sys: { type: "Array" }, total: items.length, skip: 0, limit: 100, items },
});

test("comparator accepts outcomes that differ only in variable values", () => {
  const remote = page(
    { ...entry("a", "Alpha", {
      createdAt: "2026-05-04T03:02:01.000Z", updatedAt: "2026-05-04T03:02:02.000Z",
      createdBy: link("User", "account"), automationTags: [], urn: "crn:contentful:::content:synthetic",
    }), metadata: { tags: [], concepts: [] } },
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
    "  body.metadata", "    Foliolet:   absent", "    Contentful: <object>",
    "  body.sys.archivedBy", "    Foliolet:   absent", "    Contentful: <object>",
  ].join("\n"));
  const reused = compareOutcomes(local, { status: 200, body: entry("a", "Bravo") }, ["Bravo"]);
  assert.equal(reused[0].remote, '"Bravo"');
});

const run = "foliolet-compare-0123456789abcdef";
const scope = { space: "synthetic", environment: "disposable" };
const english = {
  code: "en-US", name: "English", default: true, fallbackCode: null, optional: false,
  contentDeliveryApi: true, contentManagementApi: true,
};
const german = { ...english, code: "de", name: "German", default: false, fallbackCode: "en-US" };
const timing = { settleAfterWrite: 200, settle: 0, interval: 5, pause: 1 };

async function compareWithFake(t, options = {}, overrides = {}) {
  const contentful = await startFakeContentful(t, {
    ...scope, locales: [english, german], contentTypes: planResources(run).contentTypes, ...options,
  });
  const lines = [];
  const code = await main({
    args: [`--allow-remote-writes=${scope.space}/${scope.environment}`],
    env: {
      [managementVariable]: managementToken, [deliveryVariable]: deliveryToken,
      FOLIOLET_BIN: process.env.FOLIOLET_BIN,
    },
    endpoints: contentful.endpoints, print: (text) => lines.push(text), run, timing, ...overrides,
  });
  const output = lines.join("\n");
  for (const secret of [managementToken, deliveryToken, "Bearer", "synthetic-account", "synthetic-request"]) {
    assert.ok(!output.includes(secret), `the output does not contain ${secret}`);
  }
  return { ...contentful, code, output };
}

async function assertCleaned({ state, listEntries }, localeCount = 2) {
  assert.deepEqual(await listEntries(), []);
  assert.equal(state.contentTypes.size, 0);
  assert.equal(state.locales.length, localeCount);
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
    ["rejected token", {}, { env: {
      [managementVariable]: managementToken, [deliveryVariable]: "other-token", FOLIOLET_BIN: "foliolet",
    } }, /denied access to an operation \(401\)\.$/],
  ]) {
    await t.test(name, async (t) => {
      const result = await compareWithFake(t, options, overrides);
      assert.equal(result.code, 2);
      assert.match(result.output, message);
      assert.deepEqual(result.state.writes, []);
    });
  }
});
