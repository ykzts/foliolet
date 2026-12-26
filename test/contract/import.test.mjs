import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdir, mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const testdata = (path) => fileURLToPath(new URL(`../../testdata/${path}`, import.meta.url));
const scope = "/spaces/fixtures/environments/main";
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const unsupportedRule = /^foliolet: warning: .*"related" items: validation "linkContentType" is not supported.*\n$/;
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
  assert.match(delivery.readStderr(), unsupportedRule);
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

test("files downloaded by contentful-export are served through the Delivery SDK", async (t) => {
  const { baseURL, readStderr } = await startFoliolet(t, {
    importFile: testdata("exports/delivery.json"), assetFiles: testdata("exports"),
  });
  assert.match(readStderr(), unsupportedRule);
  const { delivery } = createClients(baseURL);
  const asset = await delivery.getAsset("cover");
  const { url } = asset.fields.file;
  assert.ok(url.startsWith(`${baseURL.origin}/files/cover/`));
  assert.deepEqual((await delivery.getEntry("intro")).fields.hero, asset);
  const response = await fetch(url, { redirect: "error", signal: AbortSignal.timeout(5000) });
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("content-type"), "image/png");
  const content = await readFile(testdata("exports/images.example.invalid/fixtures/cover.png"));
  assert.deepEqual(Buffer.from(await response.arrayBuffer()), content);
});

test("downloaded files are matched per locale, and unusable ones keep the exported URL", async (t) => {
  const received = [];
  const receiver = createServer((req, res) => {
    received.push(req.url);
    res.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const host = `127.0.0.1:${receiver.address().port}`;

  const directory = await mkdtemp(join(tmpdir(), "foliolet-import-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const exportDirectory = join(directory, "export");
  const save = async (path, content) => {
    const file = join(exportDirectory, host, path);
    await mkdir(dirname(file), { recursive: true });
    await writeFile(file, content);
  };
  await save("s/escaped/t/Karte 1 #ä.txt", "english");
  await save("s/escaped/t/card-gb.txt", "british");
  await save("s/partial/t/card.txt", "partial");
  await save("s/partial/t/empty.txt", "");
  await save("s/unlisted.txt", "unlisted");
  await writeFile(join(directory, "secret.txt"), "secret");
  await symlink("../../../secret.txt", join(exportDirectory, host, "s/link.txt"));

  const data = JSON.parse(await readFile(testdata("exports/management.json"), "utf8"));
  const [cover] = data.assets;
  const add = (id, urls) => {
    const asset = structuredClone(cover);
    asset.sys.id = id;
    asset.fields.file = Object.fromEntries(Object.entries(urls).map(([locale, url]) => [
      locale, { url, fileName: "card.txt", contentType: "text/plain" },
    ]));
    data.assets.push(asset);
    return urls;
  };
  data.assets = [];
  add("escaped", {
    "en-US": `//${host}/s/escaped/t/Karte%201%20%23%C3%A4.txt`, "en-GB": `http://${host}/s/escaped/t/card-gb.txt?token=x`,
  });
  const partial = add("partial", { "en-US": `//${host}/s/partial/t/card.txt`, "en-GB": `//${host}/s/partial/t/empty.txt` });
  const unavailable = add("unavailable", { "en-US": `//${host}/s/missing.txt`, "en-GB": `//${host}/s/link.txt` });
  const outside = add("outside", { "en-US": `//${host}/s/..%2F..%2F..%2Fsecret.txt` });
  const importFile = join(exportDirectory, "export.json");
  await writeFile(importFile, JSON.stringify(data));

  const options = { importFile, assetFiles: exportDirectory, databaseFile: join(directory, "state.db") };
  const read = async (server) => {
    const client = createClients(server.baseURL).delivery.withAllLocales;
    const { items } = await client.getAssets();
    return Object.fromEntries(items.map((item) => [item.sys.id, Object.fromEntries(
      Object.entries(item.fields.file).map(([locale, file]) => [locale, file.url]),
    )]));
  };
  const text = async (url) => {
    const response = await fetch(url, { redirect: "error", signal: AbortSignal.timeout(5000) });
    assert.equal(response.status, 200);
    return response.text();
  };
  let server = await startFoliolet(t, options);
  const urls = await read(server);
  assert.equal(await text(urls.escaped["en-US"]), "english");
  assert.equal(await text(urls.escaped["en-GB"]), "british");
  assert.equal(await text(urls.partial["en-US"]), "partial");
  assert.equal(urls.partial["en-GB"], partial["en-GB"]);
  assert.deepEqual(urls.unavailable, unavailable);
  assert.deepEqual(urls.outside, outside);
  for (const [id, locale, reason] of [
    ["partial", "en-GB", "the file is empty"], ["unavailable", "en-US", "no such file"],
    ["unavailable", "en-GB", "escapes"], ["outside", "en-US", "no such file"],
  ]) {
    assert.match(server.readStderr(), new RegExp(`warning: .*"${id}": locale "${locale}": .*${reason}.*; the exported URL is kept`));
  }
  assert.equal(server.readStderr().match(/warning: .*assets/g).length, 4);
  assert.equal((await request(server.baseURL, "/files/unlisted.txt")).status, 404);

  // The database keeps the references for the same export and files.
  await server.stop();
  server = await startFoliolet(t, options);
  assert.equal(await text((await read(server)).escaped["en-US"]), "english");
  await server.stop();
  await assert.rejects(startFoliolet(t, { ...options, assetFiles: undefined }), /created from a different seed/);
  assert.deepEqual(received, []);
});
