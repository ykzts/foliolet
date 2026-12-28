import assert from "node:assert/strict";
import { cp, mkdtemp, readdir, readFile, rename, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const testdata = (path) => fileURLToPath(new URL(`../../testdata/${path}`, import.meta.url));
const png = await readFile(testdata("seeds/local-files/files/cards/card.png"));

async function workspace(t) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-existing-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  return { directory, databaseFile: join(directory, "state.db") };
}

async function create(t, options) {
  await (await startFoliolet(t, options)).stop();
}

const reset = (baseURL) => request(baseURL, "/__foliolet/reset", {
  method: "POST", headers: { "X-Foliolet-Control": "reset" },
});

async function queryTitle(baseURL, preview) {
  const response = await request(baseURL, "/content/v1/spaces/fixtures/environments/main", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query: `{ article(id: "intro", preview: ${preview}) { title } }` }),
  });
  assert.equal(response.status, 200);
  const { data, errors } = await response.json();
  assert.equal(errors, undefined);
  return data.article.title;
}

test("a database file serves its contents through every API without the seed", async (t) => {
  const { databaseFile } = await workspace(t);
  const seedDirectory = testdata("seeds/populated/");
  const params = { entryId: "intro" };
  const retitle = (entry, title) => ({
    ...entry, fields: { ...entry.fields, title: { "en-US": title, "en-GB": title, "fr-CA": title } },
  });

  let server = await startFoliolet(t, { seedDirectory, databaseFile });
  let { entry, contentType } = createClients(server.baseURL).management;
  await entry.publish(params, await entry.update(params, retitle(await entry.get(params), "Published locally")));
  const draft = await entry.update(params, retitle(await entry.get(params), "Local draft"));
  const model = await contentType.get({ contentTypeId: "article" });
  await server.stop();

  server = await startFoliolet(t, { withoutSeed: true, databaseFile, preview: true });
  const { delivery, management } = createClients(server.baseURL);
  const { delivery: preview } = createClients(server.previewURL);
  ({ entry, contentType } = management);
  assert.deepEqual(await entry.get(params), draft);
  assert.deepEqual(await contentType.get({ contentTypeId: "article" }), model);
  assert.equal((await delivery.getEntry("intro")).fields.title, "Published locally");
  assert.equal((await preview.getEntry("intro")).fields.title, "Local draft");
  assert.equal(await queryTitle(server.baseURL, false), "Published locally");
  assert.equal(await queryTitle(server.previewURL, true), "Local draft");
  assert.equal((await request(server.baseURL, "/__foliolet/readyz")).status, 204);

  // The reset has nothing to restore and keeps everything.
  const rejected = await reset(server.baseURL);
  assert.equal(rejected.status, 501);
  assert.match(await rejected.text(), /started without a seed.*--seed or --import/);
  assert.deepEqual(await entry.get(params), draft);
  assert.equal((await request(server.baseURL, "/__foliolet/readyz")).status, 204);
  await entry.publish(params, draft);
  assert.equal((await delivery.getEntry("intro")).fields.title, "Local draft");
  await server.stop();

  // The seed still fits, and a different one is still rejected.
  await assert.rejects(startFoliolet(t, { databaseFile }), /different seed.*--reset-database/);
  server = await startFoliolet(t, { seedDirectory, databaseFile });
  assert.equal((await createClients(server.baseURL).delivery.getEntry("intro")).fields.title, "Local draft");
  assert.equal((await reset(server.baseURL)).status, 204);
  assert.equal((await createClients(server.baseURL).delivery.getEntry("intro")).fields.title, "A tiny catalog");
});

test("startup without a seed rejects unsuitable database files and leaves them unchanged", async (t) => {
  const { directory, databaseFile } = await workspace(t);
  const options = { withoutSeed: true, databaseFile };
  const required = /--seed or --import/;
  await assert.rejects(startFoliolet(t, { withoutSeed: true }), required);

  async function assertRejected(overrides, diagnostic) {
    const names = await readdir(directory);
    const contents = names.length > 0 ? await readFile(databaseFile) : undefined;
    await assert.rejects(startFoliolet(t, { ...options, ...overrides }), (error) => {
      assert.match(error.message, diagnostic);
      assert.match(error.message, required);
      return true;
    });
    assert.deepEqual(await readdir(directory), names);
    if (contents) {
      assert.deepEqual(await readFile(databaseFile), contents);
    }
  }
  const assertStateRejected = async (diagnostic) => {
    await assertRejected({}, diagnostic);
    await assertRejected({ resetDatabase: true }, /--reset-database requires/);
    await assertRejected({ upgradeDatabase: true }, /--upgrade-database requires/);
  };

  await assertStateRejected(/does not exist/);
  await writeFile(databaseFile, "");
  await assertStateRejected(/is empty/);
  await rm(databaseFile);
  const earlier = new DatabaseSync(databaseFile);
  earlier.exec(await readFile(testdata("upgrades/v0.1.2/database.sql"), "utf8"));
  earlier.close();
  await assertStateRejected(/schema version 2.*--upgrade-database/);

  // An unsuitable option does not touch a current file either.
  await rm(databaseFile);
  await create(t, { databaseFile });
  await assertRejected({ resetDatabase: true }, /--reset-database requires/);
  await assertRejected({ upgradeDatabase: true }, /--upgrade-database requires/);
  await create(t, options);
});

test("local asset files need only their directory without a seed", async (t) => {
  const { directory, databaseFile } = await workspace(t);
  const seedDirectory = join(directory, "seed");
  const assetFiles = join(directory, "moved");
  await cp(testdata("seeds/local-files/"), seedDirectory, { recursive: true });
  await create(t, { seedDirectory, databaseFile });
  await rename(join(seedDirectory, "files"), assetFiles);
  await rm(seedDirectory, { recursive: true });
  const options = { withoutSeed: true, databaseFile };
  const params = { assetId: "card" };

  // The files are unavailable, but an edit keeps their URLs local.
  let server = await startFoliolet(t, options);
  let { asset } = createClients(server.baseURL).management;
  const original = await asset.get(params);
  const { url } = original.fields.file["en-US"];
  assert.ok(url.startsWith(`${server.baseURL.origin}/files/card/`));
  const missing = await fetch(url);
  assert.equal(missing.status, 404);
  assert.equal(await missing.text(), "The asset file is unavailable.\n");
  original.fields.title["en-US"] = "Edited card";
  await asset.publish(params, await asset.update(params, original));
  const { pathname } = new URL(url);
  let stderr = await server.stopAndReadStderr();
  assert.match(stderr, new RegExp(`warning: ${pathname}: .*unavailable.*--asset-files.*cards/card\\.png`));
  assert.equal(stderr.match(/unavailable/g).length, 2);

  await rm(join(assetFiles, "cards/card-gb.svg"));
  server = await startFoliolet(t, { ...options, assetFiles });
  const { fields } = await createClients(server.baseURL).delivery.getAsset("card");
  assert.equal(fields.title, "Edited card");
  assert.equal(fields.file.url, server.baseURL.origin + pathname);
  const served = await fetch(fields.file.url);
  assert.equal(served.status, 200);
  assert.equal(served.headers.get("content-type"), "image/png");
  assert.deepEqual(Buffer.from(await served.arrayBuffer()), png);
  stderr = await server.stopAndReadStderr();
  assert.match(stderr, /warning: \/files\/card\/.*\/card-gb\.svg: .*unavailable.*no such file/);
  assert.equal(stderr.match(/unavailable/g).length, 1);

  await assert.rejects(
    startFoliolet(t, { ...options, assetFiles: join(directory, "missing") }), /open the directory of asset files/,
  );
});

test("local asset files of a database from an earlier release need one start with the seed", async (t) => {
  const { databaseFile } = await workspace(t);
  const importOptions = {
    importFile: testdata("exports/management.json"), assetFiles: testdata("exports/"), databaseFile,
  };
  const options = { withoutSeed: true, assetFiles: importOptions.assetFiles, databaseFile };
  await create(t, importOptions);
  const database = new DatabaseSync(databaseFile);
  database.exec("DROP TABLE asset_files");
  database.close();

  const localURL = async (baseURL) => {
    const { items } = await createClients(baseURL).delivery.withAllLocales.getAssets();
    const urls = items.flatMap(({ fields }) => Object.values(fields.file ?? {}).map((file) => file.url));
    return urls.find((url) => url.startsWith(`${baseURL.origin}/files/`));
  };
  let server = await startFoliolet(t, options);
  assert.equal((await fetch(await localURL(server.baseURL))).status, 404);
  assert.match(await server.stopAndReadStderr(), /unavailable.*earlier release.*--seed or --import/);

  await create(t, importOptions);
  server = await startFoliolet(t, options);
  assert.equal((await fetch(await localURL(server.baseURL))).status, 200);
  assert.doesNotMatch(await server.stopAndReadStderr(), /unavailable/);
});
