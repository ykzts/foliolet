import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seedDirectory = fileURLToPath(new URL("../../testdata/seeds/metadata-tags", import.meta.url));
const scope = "/spaces/fixtures/environments/main";
const filter = "metadata.tags.sys.id[in]";
const ids = (page) => page.items.map(({ sys }) => sys.id);
const link = (id) => ({ sys: { type: "Link", linkType: "Tag", id } });

async function collection(baseURL, kind, query) {
  const response = await request(baseURL, `${scope}/${kind}?${new URLSearchParams(query)}`);
  assert.equal(response.status, 200);
  return response.json();
}

test("REST metadata returns public tags for singles, selected items, and includes", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  for (const [url, tag] of [[baseURL, "nature"], [previewURL, "water"]]) {
    const { delivery } = createClients(url);
    assert.deepEqual((await delivery.getEntry("b-changed")).metadata, { tags: [link(tag)], concepts: [] });
    assert.deepEqual((await delivery.getAsset("a-photo")).metadata, { tags: [link(tag)], concepts: [] });
    assert.deepEqual((await delivery.getEntry("a-untagged")).metadata, { tags: [], concepts: [] });
    assert.deepEqual((await delivery.getAsset("b-private")).metadata, { tags: [], concepts: [] });

    const page = await collection(url, "entries", {
      [filter]: tag === "nature" ? "water" : "nature",
      "sys.id": "c-tagged", select: "fields,metadata.tags",
    });
    assert.deepEqual(page.items[0].metadata, { tags: [link("nature"), link("water")] });
    assert.deepEqual(page.includes.Entry[0].metadata, { tags: [link(tag)], concepts: [] });
    assert.deepEqual(page.includes.Asset[0].metadata, { tags: [link(tag)], concepts: [] });
  }
});

test("REST and SDK tag queries match any tag before ordering, pagination, and selection", async (t) => {
  const { baseURL, previewURL } = await startFoliolet(t, { seedDirectory, preview: true });
  for (const [url, entries, assets, natureEntries, natureAssets] of [
    [baseURL, ["b-changed", "c-tagged"], ["a-photo"], ["b-changed", "c-tagged"], ["a-photo"]],
    [previewURL, ["b-changed", "c-tagged", "d-draft"], ["a-photo", "c-draft"], ["c-tagged", "d-draft"], ["c-draft"]],
  ]) {
    const { delivery } = createClients(url);
    for (const [kind, get, expected, nature] of [
      ["entries", (query) => delivery.getEntries(query), entries, natureEntries],
      ["assets", (query) => delivery.getAssets(query), assets, natureAssets],
    ]) {
      const order = "sys.id";
      const raw = await collection(url, kind, { [filter]: "nature,water", order });
      assert.equal(raw.total, expected.length);
      assert.deepEqual(ids(raw), expected);
      assert.deepEqual(ids(await get({ [filter]: ["nature", "water"], order: [order] })), expected);
      assert.deepEqual(ids(await get({ [filter]: ["nature"], order: [order] })), nature);
      assert.deepEqual(ids(await get({ [filter]: ["missing", "internal", "Nature"] })), []);

      const page = await collection(url, kind, {
        [filter]: "nature,water", order, skip: 1, limit: 1, select: "sys.id",
      });
      assert.equal(page.total, expected.length);
      assert.deepEqual(page.items, expected.slice(1, 2).map((id) => ({ sys: { id } })));

      for (const value of ["", "nature,", "nature,,water", "nature, water", "nature/water"]) {
        const response = await request(url, `${scope}/${kind}?${new URLSearchParams({ [filter]: value })}`);
        assert.equal(response.status, 400);
        assert.equal((await response.json()).sys.id, "InvalidQuery");
      }
      await assert.rejects(get({ [filter]: ["nature", ""] }), { name: "InvalidQuery" });
      const repeated = new URLSearchParams([[filter, "nature"], [filter, "water"]]);
      assert.equal((await request(url, `${scope}/${kind}?${repeated}`)).status, 400);
    }
  }
});

test("tags persist without the seed, follow publishing, and return to their seed values on reset", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-metadata-tags-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const databaseFile = join(directory, "state.db");
  const original = await startFoliolet(t, { seedDirectory, databaseFile });
  const { management } = createClients(original.baseURL);
  const ref = { entryId: "b-changed" };
  const draft = await management.entry.get(ref);
  await management.entry.publish(ref, await management.entry.update(ref, draft));
  await original.stop();

  const reopened = await startFoliolet(t, { databaseFile, withoutSeed: true });
  const { delivery } = createClients(reopened.baseURL);
  assert.deepEqual((await delivery.getEntry(ref.entryId)).metadata.tags, [link("water")]);
  await reopened.stop();

  const resettable = await startFoliolet(t, { seedDirectory, databaseFile });
  const reset = await request(resettable.baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  const restored = createClients(resettable.baseURL).delivery;
  assert.deepEqual((await restored.getEntry(ref.entryId)).metadata.tags, [link("nature")]);
});
