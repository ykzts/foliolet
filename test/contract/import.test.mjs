import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const testdata = (path) => fileURLToPath(new URL(`../../testdata/${path}`, import.meta.url));
const scope = "/spaces/fixtures/environments/main";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const ids = ["intro", "edited", "draft", "missing"];

async function observe(baseURL) {
  const read = async (path, headers) => {
    const response = await request(baseURL, path, { headers });
    return { path, status: response.status, body: await response.json() };
  };
  const { delivery, management } = createClients(baseURL);
  return {
    delivery: await Promise.all([
      ...["", "?locale=en-GB", "?locale=*"].flatMap((query) => [
        `${scope}/entries${query}`, `${scope}/assets${query}`, `${scope}/assets/cover${query}`,
      ]),
      ...ids.map((id) => `${scope}/entries/${id}`),
      `${scope}/entries?content_type=article&order=-fields.rank`,
    ].map((path) => read(path))),
    management: await Promise.all([
      "/spaces/fixtures", scope, `${scope}/content_types/article`, `${scope}/entries`,
      `${scope}/assets`, `${scope}/assets/cover`,
      ...ids.map((id) => `${scope}/entries/${id}`),
    ].map((path) => read(path, cma))),
    sdk: JSON.parse(JSON.stringify([
      await delivery.withoutLinkResolution.getEntries(), await management.entry.getMany({}),
    ])),
  };
}

for (const name of ["management", "delivery"]) {
  test(`a ${name} export matches the equivalent native seed before and after a reset`, async (t) => {
    const [native, imported] = await Promise.all([
      startFoliolet(t, { seedDirectory: testdata(`seeds/exported-${name}`) }),
      startFoliolet(t, { importFile: testdata(`exports/${name}.json`) }),
    ]);
    const expected = await observe(native.baseURL);
    assert.deepEqual(await observe(imported.baseURL), expected);

    const { management } = createClients(imported.baseURL);
    const entry = await management.entry.get({ entryId: "intro" });
    entry.fields.title["en-US"] = "Changed after import";
    await management.entry.publish({ entryId: "intro" }, await management.entry.update({ entryId: "intro" }, entry));
    assert.notDeepEqual(await observe(imported.baseURL), expected);
    const reset = await request(imported.baseURL, "/__foliolet/reset", {
      method: "POST", headers: { "X-Foliolet-Control": "reset" },
    });
    assert.equal(reset.status, 204);
    assert.deepEqual(await observe(imported.baseURL), expected);
  });
}

test("newer draft values reach Delivery only through the published export", async (t) => {
  const [management, delivery] = await Promise.all(["management", "delivery"].map((name) => (
    startFoliolet(t, { importFile: testdata(`exports/${name}.json`) })
  )));
  const path = `${scope}/entries/edited`;
  assert.equal((await request(management.baseURL, path)).status, 404);
  const draft = await (await request(management.baseURL, path, { headers: cma })).json();
  assert.equal(draft.fields.title["en-US"], "Unpublished rewrite");
  assert.match(management.readStderr(), /warning: .*"edited": version 7 has changes after published version 4/);

  const published = await (await request(delivery.baseURL, path)).json();
  assert.equal(published.fields.title, "Published original");
  assert.equal(delivery.readStderr(), "");
});

test("exported webhooks and asset URLs receive no requests", async (t) => {
  const received = [];
  const receiver = createServer((req, res) => {
    received.push(req.url);
    res.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const target = `http://127.0.0.1:${receiver.address().port}`;

  const directory = await mkdtemp(join(tmpdir(), "foliolet-import-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const importFile = join(directory, "export.json");
  const data = JSON.parse(await readFile(testdata("exports/management.json"), "utf8"));
  data.webhooks[0].url = `${target}/webhook`;
  data.webhooks[0].topics = ["*.*"];
  data.assets[0].fields.file["en-US"].url = `${target}/asset`;
  await writeFile(importFile, JSON.stringify(data));

  const { baseURL } = await startFoliolet(t, { importFile });
  const asset = await (await request(baseURL, `${scope}/assets/cover`)).json();
  assert.equal(asset.fields.file.url, `${target}/asset`);
  const published = await request(baseURL, `${scope}/entries/draft/published`, {
    method: "PUT", headers: { ...cma, "X-Contentful-Version": "3" },
  });
  assert.equal(published.status, 200);
  const event = published.headers.get("x-foliolet-event");
  const outcome = await (await request(baseURL, `/__foliolet/deliveries/${event}?wait_ms=1000`)).json();
  assert.deepEqual([outcome.outcome, outcome.deliveries], ["success", []]);
  assert.deepEqual(received, []);
});
