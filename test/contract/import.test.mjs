import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdir, mkdtemp, readdir, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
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
  assert.match(await management.stopAndReadStderr(), /warning: .*"edited": version 7 has changes after published version 4/);

  const published = await (await request(delivery.baseURL, path)).json();
  assert.equal(published.fields.title, "Published original");
  assert.equal(await delivery.stopAndReadStderr(), "");
});

test("import preserves only verified public tag assignments and warns about dropped assignments", async (t) => {
  const document = JSON.parse(await readFile(testdata("exports/delivery.json"), "utf8"));
  const link = (linkType, id) => ({ sys: { type: "Link", linkType, id } });
  const tag = (id, visibility) => ({ sys: { type: "Tag", id, visibility } });
  document.tags = [tag("nature", "public"), tag("secret", "private"), tag("unknown")];
  document.entries[0].metadata.tags = [link("Tag", "nature"), link("Tag", "secret"), link("Tag", "missing")];
  document.assets[0].metadata.tags = [link("Tag", "nature"), link("Tag", "unknown"), link("Asset", "nature")];
  document.assets[0].metadata.concepts = [link("TaxonomyConcept", "fixture-assignment")];
  const directory = await mkdtemp(join(tmpdir(), "foliolet-import-metadata-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const importFile = join(directory, "export.json");
  await writeFile(importFile, JSON.stringify(document));
  const instance = await startFoliolet(t, { importFile, preview: true });
  const { delivery } = createClients(instance.baseURL);
  const expected = { tags: [link("Tag", "nature")], concepts: [] };
  assert.deepEqual((await delivery.getEntry(document.entries[0].sys.id)).metadata, expected);
  assert.deepEqual((await delivery.getAsset(document.assets[0].sys.id)).metadata, expected);
  const preview = createClients(instance.previewURL).delivery;
  const filtered = await preview.getAssets({ "metadata.tags.sys.id[in]": ["nature"] });
  assert.deepEqual(filtered.items.map(({ sys }) => sys.id), [document.assets[0].sys.id]);
  const warnings = await instance.stopAndReadStderr();
  assert.match(warnings, /entries\[0\] "intro": dropped metadata assignments \(tags: 2, concepts: 0\)/);
  assert.match(warnings, /assets\[0\] "cover": dropped metadata assignments \(tags: 2, concepts: 1\)/);
});

test("imported field settings upgrade a database that predates omissions", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-import-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const importFile = join(directory, "export.json");
  const databaseFile = join(directory, "state.db");
  const data = JSON.parse(await readFile(testdata("exports/delivery.json"), "utf8"));
  const article = data.contentTypes.find(({ sys }) => sys.id === "article");
  const rank = article.fields.find(({ id }) => id === "rank");
  const title = article.fields.find(({ id }) => id === "title");
  const note = { sys: { ...article.sys, id: "note" }, name: "Note", fields: [{ ...rank }] };
  data.contentTypes.push(note);
  // Before this upgrade the import treated "omitted": true as false.
  await writeFile(importFile, JSON.stringify(data));
  const legacy = await startFoliolet(t, { importFile, databaseFile });
  const { delivery, management } = createClients(legacy.baseURL);
  assert.equal((await delivery.getEntry("intro")).fields.rank, 5);
  const original = await management.entry.get({ entryId: "intro" });
  const draft = structuredClone(original);
  draft.fields.rank["en-US"] = 42;
  const edited = await management.entry.update({ entryId: "intro" }, draft);
  const noteParams = { contentTypeId: "note" };
  const noteDraft = await management.contentType.get(noteParams);
  const editedNote = await management.contentType.update(noteParams, { ...noteDraft, name: "Local note" });
  await legacy.stop();

  rank.omitted = true;
  title.defaultValue = { "en-US": "Untitled" };
  note.fields[0].omitted = true;
  note.fields[0].defaultValue = { "en-US": 1 };
  const options = { importFile, preview: true };
  await writeFile(importFile, JSON.stringify({ ...data, contentTypes: [{ ...article, name: "Changed article" }, note] }));
  const databaseBeforeMigration = await readFile(databaseFile);
  await assert.rejects(startFoliolet(t, { ...options, databaseFile }), /different seed/);
  assert.deepEqual(await readFile(databaseFile), databaseBeforeMigration);
  assert.deepEqual((await readdir(directory)).sort(), ["export.json", "state.db"]);
  await writeFile(importFile, JSON.stringify(data));
  const read = async (url, path, headers) => {
    const response = await request(url, path, { headers });
    assert.equal(response.status, 200);
    return response.json();
  };
  for (const [fileOptions, expectedRank, migrates] of [
    [{}, 5, false], [{ databaseFile }, 42, true], [{ databaseFile }, 42, false],
  ]) {
    const server = await startFoliolet(t, { ...options, ...fileOptions });
    const path = `${scope}/entries/intro`;
    for (const url of [server.baseURL, server.previewURL]) {
      const { fields } = await read(url, path);
      assert.ok(fields.title);
      assert.equal(Object.hasOwn(fields, "rank"), false);
      const response = await request(url, "/content/v1/spaces/fixtures", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ query: '{ __type(name: "Article") { fields { name } } }' }),
      });
      assert.equal(response.status, 200);
      const schema = await response.json();
      const names = schema.data.__type.fields.map(({ name }) => name);
      assert.ok(names.includes("title"));
      assert.ok(!names.includes("rank"));
    }
    const stored = await read(server.baseURL, path, cma);
    assert.equal(stored.fields.rank["en-US"], expectedRank);
    const model = await read(server.baseURL, `${scope}/content_types/article`, cma);
    assert.equal(model.fields.find(({ id }) => id === "rank").omitted, true);
    const { management } = createClients(server.baseURL);
    const created = await management.entry.create({ contentTypeId: "article" }, { fields: {} });
    assert.deepEqual(created.fields, { title: title.defaultValue });
    assert.deepEqual(stored, fileOptions.databaseFile ? edited : original);
    if (fileOptions.databaseFile) {
      assert.deepEqual(await read(server.baseURL, `${scope}/content_types/note`, cma), editedNote);
    }
    const stderr = await server.stopAndReadStderr();
    if (migrates) {
      const backups = (await readdir(directory)).filter((name) => name.startsWith("state.db.backup-"));
      assert.equal(backups.length, 1);
      const backup = join(directory, backups[0]);
      assert.equal(stderr, `foliolet: pre-migration database backup: ${JSON.stringify(backup)}\n`);
      const restored = await startFoliolet(t, { databaseFile: backup, withoutSeed: true });
      const restoredDraft = await read(restored.baseURL, path, cma);
      assert.deepEqual(restoredDraft, edited);
      assert.equal((await createClients(restored.baseURL).delivery.getEntry("intro")).fields.rank, 5);
      await restored.stop();
    } else {
      assert.equal(stderr, "");
    }
  }
  assert.equal((await readdir(directory)).filter((name) => name.startsWith("state.db.backup-")).length, 1);
});

test("imported defaults upgrade a database that already has omissions", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-import-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const importFile = join(directory, "export.json");
  const databaseFile = join(directory, "state.db");
  const options = { importFile, databaseFile };
  const data = JSON.parse(await readFile(testdata("exports/delivery.json"), "utf8"));
  const article = data.contentTypes.find(({ sys }) => sys.id === "article");
  const rank = article.fields.find(({ id }) => id === "rank");
  const title = article.fields.find(({ id }) => id === "title");
  rank.omitted = true;
  await writeFile(importFile, JSON.stringify(data));

  const legacy = await startFoliolet(t, options);
  const { management } = createClients(legacy.baseURL);
  const params = { contentTypeId: "article" };
  const existing = await management.entry.createWithId({ ...params, entryId: "local" }, { fields: {} });
  const imported = await management.entry.get({ entryId: "intro" });
  await legacy.stop();

  title.defaultValue = { "en-US": "Untitled", "en-GB": null };
  await writeFile(importFile, JSON.stringify(data));
  for (const entryId of ["after-migration", "after-restart"]) {
    const server = await startFoliolet(t, options);
    const { delivery, management } = createClients(server.baseURL);
    assert.deepEqual(await management.entry.get({ entryId: "intro" }), imported);
    assert.deepEqual(await management.entry.get({ entryId: "local" }), existing);
    assert.equal(Object.hasOwn((await delivery.getEntry("intro")).fields, "rank"), false);
    const created = await management.entry.createWithId({ ...params, entryId }, { fields: {} });
    assert.deepEqual(created.fields, { title: title.defaultValue });
    const stderr = await server.stopAndReadStderr();
    if (entryId === "after-migration") {
      assert.match(stderr, /pre-migration database backup:/);
    } else {
      assert.equal(stderr, "");
    }
  }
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
  const { baseURL, stopAndReadStderr } = await startFoliolet(t, {
    importFile: testdata("exports/delivery.json"), assetFiles: testdata("exports"),
  });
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
  assert.equal(await stopAndReadStderr(), "");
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
  assert.equal((await request(server.baseURL, "/files/unlisted.txt")).status, 404);
  const stderr = await server.stopAndReadStderr();
  for (const [id, locale, reason] of [
    ["partial", "en-GB", "the file is empty"], ["unavailable", "en-US", "no such file"],
    ["unavailable", "en-GB", "escapes"], ["outside", "en-US", "no such file"],
  ]) {
    assert.match(stderr, new RegExp(`warning: .*"${id}": locale "${locale}": .*${reason}.*; the exported URL is kept`));
  }
  assert.equal(stderr.match(/warning: .*assets/g).length, 4);

  // The database keeps the references for the same export and files.
  server = await startFoliolet(t, options);
  assert.equal(await text((await read(server)).escaped["en-US"]), "english");
  await server.stop();
  await assert.rejects(startFoliolet(t, { ...options, assetFiles: undefined }), /created from a different seed/);
  assert.deepEqual(received, []);
});
