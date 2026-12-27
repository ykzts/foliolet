import assert from "node:assert/strict";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/graphql/", import.meta.url));
const entries = "/spaces/fixtures/environments/main/entries";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };

// JavaScript serializes 1.0 as 1, so the tests keep numbers as JSON text. The
// graphql seed also publishes "intro" with rank 2 and "second" with rank 1.
const ranks = {
  "r-exponent": "1e0",
  "r-fifteen": "1.50e+1",
  "r-fraction": "1.0",
  "r-int32": "2147483647.0",
  "r-lower": "-90071992547409920e-1",
  "r-plain": "1",
  "r-upper": "9007199254740992.0",
  "r-wide": "2147483648.0",
  "r-zero": "-0.0",
};
const ascending = [
  "r-lower", "r-zero", "r-exponent", "r-fraction", "r-plain", "second", "intro", "r-fifteen",
  "r-int32", "r-wide", "r-upper",
];
// Management rejects these values, but a native seed can publish them. The first
// two round to an integer in floating-point arithmetic.
const unreadable = {
  "s-near-one": "1.00000000000000000001",
  "s-near-upper": "9007199254740992.5",
  "s-half": "15e-1",
  "s-overflow": "1e19",
};
// The seed can also publish an integer beyond the Management bounds, which must
// not be confused with the bound.
const beyond = { "s-beyond": "9007199254740993.0" };

async function read(baseURL, path, options, status = 200) {
  const response = await request(baseURL, path, options);
  const text = await response.text();
  assert.equal(response.status, status, `${path}: ${text}`);
  return text;
}

async function find(baseURL, query) {
  const page = JSON.parse(await read(baseURL, `/spaces/fixtures/entries?content_type=article&${query}`));
  assert.equal(page.total, page.items.length);
  return page.items.map(({ sys }) => sys.id);
}

const graphql = async (baseURL, body) => JSON.parse(await read(baseURL, "/content/v1/spaces/fixtures", {
  method: "POST", headers: { "Content-Type": "application/json" }, body,
}));

async function checkRest(baseURL, { stored, order, invalid = [] }) {
  for (const [id, literal] of Object.entries(stored)) {
    assert.ok((await read(baseURL, `${entries}/${id}`)).includes(`"rank":${literal}}`), `${id} keeps ${literal}`);
  }
  const from = (first, last = order.at(-1)) => order.slice(order.indexOf(first), order.indexOf(last) + 1);
  for (const [filter, expected] of [
    ["fields.rank=1", ["r-exponent", "r-fraction", "r-plain", "second"]],
    ["fields.rank=15", ["r-fifteen"]],
    ["fields.rank=0", ["r-zero"]],
    ["fields.rank=-0", ["r-zero"]],
    ["fields.rank[in]=15,2", ["intro", "r-fifteen"]],
    ["fields.rank[ne]=1&fields.rank[lte]=15", ["r-lower", "r-zero", "intro", "r-fifteen"]],
    ["fields.rank[gt]=1&fields.rank[lt]=2147483648", from("intro", "r-int32")],
    ["fields.rank=9007199254740992", ["r-upper"]],
    ["fields.rank=-9007199254740992", ["r-lower"]],
    ["fields.rank[gte]=9007199254740992", from("r-upper")],
    ["fields.rank[lte]=-9007199254740992", ["r-lower"]],
  ]) {
    assert.deepEqual(await find(baseURL, `${filter}&order=fields.rank`), expected, filter);
  }
  assert.deepEqual(await find(baseURL, "fields.rank[exists]=true&order=fields.rank"), [...order, ...invalid]);
  const descending = (await find(baseURL, "fields.rank[exists]=true&order=-fields.rank,-sys.id"));
  assert.deepEqual(descending, [...order.toReversed(), ...invalid.toReversed()]);

  // Query operands stay plain integers, whatever notation the values have.
  for (const operand of ["1.0", "1e0", "1.5"]) {
    const problem = JSON.parse(await read(baseURL, `/spaces/fixtures/entries?content_type=article&fields.rank=${operand}`, {}, 400));
    assert.equal(problem.sys.id, "InvalidQuery");
  }
}

async function checkGraphQL(baseURL, { order, invalid = [] }) {
  const wide = order.filter((id) => ["r-lower", "r-upper", "r-wide", "s-beyond"].includes(id));
  const single = await graphql(baseURL, JSON.stringify({ query: `{
    fraction: article(id: "r-fraction") { rank }
    exponent: article(id: "r-exponent") { rank }
    fifteen: article(id: "r-fifteen") { rank }
    zero: article(id: "r-zero") { rank }
    int32: article(id: "r-int32") { rank }
    one: articleCollection(where: { rank: 1 }, order: sys_id_ASC) { total items { sys { id } rank } }
    ordered: articleCollection(order: [rank_DESC, sys_id_DESC]) { items { sys { id } } }
  }` }));
  assert.deepEqual(single, {
    data: {
      fraction: { rank: 1 }, exponent: { rank: 1 }, fifteen: { rank: 15 }, zero: { rank: 0 },
      int32: { rank: 2147483647 },
      one: {
        total: 4,
        items: ["r-exponent", "r-fraction", "r-plain", "second"].map((id) => ({ sys: { id }, rank: 1 })),
      },
      ordered: { items: [...order.toReversed(), ...invalid.toReversed()].map((id) => ({ sys: { id } })) },
    },
  });

  // A stored integer beyond 32 bits is an error, but an unreadable value is only null.
  const { data, errors } = await graphql(baseURL, JSON.stringify({
    query: "{ articleCollection(order: [rank_ASC, sys_id_ASC]) { items { sys { id } rank } } }",
  }));
  const { items } = data.articleCollection;
  assert.deepEqual(errors.map(({ message, path }) => [message, items[path[2]].sys.id, path[3]]),
    wide.map((id) => ["GraphQL Int is out of range", id, "rank"]));
  assert.deepEqual(items.filter(({ rank }) => rank === null).map(({ sys }) => sys.id), [...wide, ...invalid]);

  for (const body of [
    '{"query":"{ articleCollection(where: { rank: 1.0 }) { total } }"}',
    '{"query":"query A($rank: Int) { articleCollection(where: { rank: $rank }) { total } }","variables":{"rank":1.0}}',
    '{"query":"query A($rank: Int) { articleCollection(where: { rank: $rank }) { total } }","variables":{"rank":2147483648}}',
  ]) {
    assert.ok((await graphql(baseURL, body)).errors?.length, body);
  }
}

test("integers written as JSON decimals and exponents read the same after publication", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  const save = (id, literal, status) => read(baseURL, `${entries}/${id}`, {
    method: "PUT", headers: { ...cma, "X-Contentful-Content-Type": "article" },
    body: `{"fields":{"rank":{"en-US":${literal}}}}`,
  }, status);
  for (const [id, literal] of Object.entries(ranks)) {
    await save(id, literal, 201);
  }
  for (const [id, literal] of Object.entries({ ...unreadable, ...beyond })) {
    assert.equal(JSON.parse(await save(id, literal, 422)).sys.id, "InvalidEntry");
  }

  await checkRest(previewURL, { stored: ranks, order: ascending });
  assert.deepEqual(await find(baseURL, "fields.rank=1"), ["second"]);
  for (const id of Object.keys(ranks)) {
    await read(baseURL, `${entries}/${id}/published`, {
      method: "PUT", headers: { ...cma, "X-Contentful-Version": "1" },
    });
  }
  await checkRest(baseURL, { stored: ranks, order: ascending });
  await checkRest(previewURL, { stored: ranks, order: ascending });
  await checkGraphQL(baseURL, { order: ascending });
});

test("integers in a native seed read the same in every JSON notation", async (t) => {
  const seed = JSON.parse(await readFile(join(seedDirectory, "seed.json"), "utf8"));
  const stored = { ...ranks, ...unreadable, ...beyond };
  for (const id of Object.keys(stored)) {
    seed.entries.push({ id, contentType: "article", status: "published", fields: { rank: { "en-US": `literal ${id}` } } });
  }
  const directory = await mkdtemp(join(tmpdir(), "foliolet-integers-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  await writeFile(join(directory, "seed.json"),
    JSON.stringify(seed).replace(/"literal ([^"]+)"/g, (_, id) => stored[id]));

  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory: directory, preview: true });
  const expected = { stored, order: [...ascending, "s-beyond"], invalid: Object.keys(unreadable).sort() };
  await checkRest(baseURL, expected);
  await checkRest(previewURL, expected);
  await checkGraphQL(baseURL, expected);
});
