import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createClients, startFoliolet } from "./harness.mjs";

const count = 154;
const numbered = (prefix) => Array.from({ length: count }, (_, i) => `${prefix}-${String(i).padStart(3, "0")}`);
const idsOf = (items) => items.map(({ sys }) => sys.id);

async function start(t) {
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-list-"));
  t.after(() => rm(seedDirectory, { recursive: true, force: true }));
  // The seed declares resources in reverse to separate its order from the IDs.
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space: "fixtures", environment: "main",
    locales: [{ code: "en-US", default: true }],
    contentTypes: [{ id: "article" }, { id: "author" }, { id: "unused" }],
    entries: numbered("entry").map((id, i) => ({ id, contentType: i % 7 ? "article" : "author" })).reverse(),
    assets: numbered("asset").map((id) => ({ id })).reverse(),
  }));
  const webhooks = Array.from({ length: count }, (_, i) => ({
    name: `Webhook ${i}`, url: "http://127.0.0.1:9000", topics: ["ContentManagement.Entry.publish"],
  }));
  return startFoliolet(t, { seedDirectory, webhooks });
}

async function readPages(list, query) {
  const ids = [];
  let page;
  do {
    page = await list.getMany({ query: { ...query, skip: ids.length } });
    assert.equal(page.skip, ids.length);
    assert.equal(page.limit, query.limit);
    assert.ok(page.items.length > 0 && page.items.length <= query.limit);
    ids.push(...idsOf(page.items));
  } while (ids.length < page.total);
  return ids;
}

test("the Management SDK pages through every entry, asset, and webhook definition", async (t) => {
  const { baseURL } = await start(t);
  const { management } = createClients(baseURL);
  for (const [name, expected] of [
    ["entry", numbered("entry")],
    ["asset", numbered("asset")],
    ["webhook", Array.from({ length: count }, (_, i) => `static-${i + 1}`)],
  ]) {
    const list = management[name];
    const first = await list.getMany({});
    assert.deepEqual([first.total, first.skip, first.limit], [count, 0, 100]);
    assert.deepEqual(idsOf(first.items), expected.slice(0, 100));

    assert.deepEqual(await readPages(list, { limit: 100 }), expected);
    assert.deepEqual(await readPages(list, { limit: 40 }), expected);
    assert.deepEqual(idsOf((await list.getMany({ query: { limit: 1000 } })).items), expected);
    const beyond = await list.getMany({ query: { skip: count } });
    assert.deepEqual([beyond.total, beyond.skip, beyond.items], [count, count, []]);
    await assert.rejects(list.getMany({ query: { order: "sys.id" } }), { name: "BadRequest" });
  }
});

test("the Management SDK filters entries by content type before paging", async (t) => {
  const { baseURL } = await start(t);
  const { management } = createClients(baseURL);
  const authors = numbered("entry").filter((_, i) => i % 7 === 0);
  const articles = numbered("entry").filter((_, i) => i % 7 !== 0);
  assert.deepEqual(await readPages(management.entry, { content_type: "author", limit: 5 }), authors);
  assert.deepEqual(await readPages(management.entry, { content_type: "article", limit: 100 }), articles);

  const page = await management.entry.getMany({ query: { content_type: "author", skip: 20, limit: 5 } });
  assert.equal(page.total, authors.length);
  assert.deepEqual(idsOf(page.items), authors.slice(20));
  assert.equal((await management.entry.getMany({ query: { content_type: "unused" } })).total, 0);
  await assert.rejects(management.entry.getMany({ query: { content_type: "missing" } }), { name: "BadRequest" });
  await assert.rejects(management.asset.getMany({ query: { content_type: "article" } }), { name: "BadRequest" });
});
