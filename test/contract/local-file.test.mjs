import assert from "node:assert/strict";
import { once } from "node:events";
import { cp, mkdir, mkdtemp, readFile, rename, rm, symlink, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const fixture = fileURLToPath(new URL("../../testdata/seeds/local-files/", import.meta.url));
const png = await readFile(join(fixture, "files/cards/card.png"));
const svg = await readFile(join(fixture, "files/cards/card-gb.svg"));

async function workspace(t) {
  const directory = await mkdtemp(join(tmpdir(), "foliolet-files-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const seedDirectory = join(directory, "seed");
  await cp(fixture, seedDirectory, { recursive: true });
  return { directory, seedDirectory };
}

async function assertFile(url, content, contentType) {
  const response = await fetch(url, { redirect: "error", signal: AbortSignal.timeout(5000) });
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("content-type"), contentType);
  assert.deepEqual(Buffer.from(await response.arrayBuffer()), content);
}

test("the Delivery SDK returns fetchable URLs for local files of an asset and a linked asset", async (t) => {
  const { baseURL, stopAndReadStderr } = await startFoliolet(t, { seedDirectory: fixture });
  const { delivery } = createClients(baseURL);
  const asset = await delivery.getAsset("card");
  const { url, ...metadata } = asset.fields.file;
  assert.ok(url.startsWith(`${baseURL.origin}/files/card/`));
  assert.deepEqual(metadata, {
    fileName: "card.png", contentType: "image/png", details: { size: png.length, image: { width: 1, height: 1 } },
  });
  await assertFile(url, png, "image/png");
  // Transformation parameters do not change the file.
  await assertFile(`${url}?w=10&fm=webp`, png, "image/png");

  assert.deepEqual((await delivery.getEntry("cards")).fields.image, asset);
  const assets = await delivery.getAssets({ "sys.id": "card", select: "fields.file" });
  assert.deepEqual(assets.items[0].fields, { file: asset.fields.file });

  const translated = (await delivery.getAsset("card", { locale: "en-GB" })).fields.file.url;
  await assertFile(translated, svg, "image/svg+xml");
  const localized = (await delivery.withAllLocales.getAsset("card")).fields.file;
  assert.deepEqual([localized["en-US"].url, localized["en-GB"].url], [url, translated]);
  assert.equal((await delivery.getAsset("remote")).fields.file.url, "//example.invalid/remote.png");

  // A client that uses another name for the server receives that name.
  const alias = await request(new URL(`http://localhost:${baseURL.port}`), "/spaces/fixtures/assets/card");
  assert.equal((await alias.json()).fields.file.url, url.replace("127.0.0.1", "localhost"));
  assert.equal(await stopAndReadStderr(), "");
});

test("local asset diagnostics log only ignored Images API parameter names", async (t) => {
  const { baseURL, previewURL, stopAndReadStderr } = await startFoliolet(t, {
    seedDirectory: fixture, preview: true, warnIgnoredImageParams: true,
  });
  const { url } = (await createClients(baseURL).delivery.getAsset("card")).fields.file;
  const { pathname } = new URL(url);
  await assertFile(url, png, "image/png");
  await assertFile(`${url}?cache=private-value&width=10`, png, "image/png");
  await assertFile(`${url}?%77=10&w=12&fm=webp&cache=private-value`, png, "image/png");

  const head = await request(previewURL, `${pathname}?h=20`, { method: "HEAD" });
  assert.equal(head.status, 200);
  assert.equal(head.headers.get("content-type"), "image/png");
  assert.equal(head.headers.get("content-length"), String(png.length));
  assert.equal(await head.text(), "");

  const range = await request(baseURL, `${pathname}?fit=`, { headers: { Range: "bytes=1-3" } });
  assert.equal(range.status, 206);
  assert.equal(range.headers.get("content-range"), `bytes 1-3/${png.length}`);
  assert.equal(await range.text(), "PNG");

  assert.equal(await stopAndReadStderr(), [
    "foliolet: warning: local asset request ignored Images API parameters: fm, w",
    "foliolet: warning: local asset request ignored Images API parameters: h",
    "foliolet: warning: local asset request ignored Images API parameters: fit",
    "",
  ].join("\n"));
});

test("a local file URL in a Text field does not add the asset to includes", async (t) => {
  const { seedDirectory } = await workspace(t);
  const seedPath = join(seedDirectory, "seed.json");
  const seed = JSON.parse(await readFile(seedPath, "utf8"));
  seed.contentTypes[0].fields.push({ id: "body", name: "Body", type: "Text" });
  await writeFile(seedPath, JSON.stringify(seed));

  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { delivery, management } = createClients(baseURL);
  const { url } = (await delivery.getAsset("card")).fields.file;
  const body = `![Card](${url})`;
  const entryId = "url-only";
  const draft = await management.entry.createWithId({ contentTypeId: "article", entryId }, {
    fields: { title: { "en-US": "Card URL" }, body: { "en-US": body } },
  });
  await management.entry.publish({ entryId }, draft);

  const path = "/spaces/fixtures/environments/main/entries";
  for (const include of [0, 1, 2]) {
    const query = { "sys.id": entryId, include };
    const response = await request(baseURL, `${path}?${new URLSearchParams(query)}`);
    assert.equal(response.status, 200);
    const raw = await response.json();
    const sdk = await delivery.withoutLinkResolution.getEntries(query);
    for (const result of [raw, sdk]) {
      assert.deepEqual(result.items.map(({ sys, fields }) => [sys.id, fields.body]), [[entryId, body]]);
      assert.deepEqual(result.includes?.Asset ?? [], []);
    }
  }
});

test("local files support HEAD, ranges and other origins, and nothing else is served", async (t) => {
  const { seedDirectory } = await workspace(t);
  await writeFile(join(seedDirectory, "files/unlisted.txt"), "unlisted");
  const { baseURL } = await startFoliolet(t, { seedDirectory });
  const { url } = (await createClients(baseURL).delivery.getAsset("card")).fields.file;
  const { pathname } = new URL(url);
  const origin = { Origin: "http://app.example" };

  const head = await request(baseURL, pathname, { method: "HEAD", headers: origin });
  assert.equal(head.status, 200);
  assert.equal(head.headers.get("content-type"), "image/png");
  assert.equal(head.headers.get("content-length"), String(png.length));
  assert.equal(head.headers.get("accept-ranges"), "bytes");
  assert.equal(head.headers.get("access-control-allow-origin"), "*");

  const range = await request(baseURL, pathname, { headers: { ...origin, Range: "bytes=1-3" } });
  assert.equal(range.status, 206);
  assert.equal(range.headers.get("content-range"), `bytes 1-3/${png.length}`);
  assert.equal(range.headers.get("content-type"), "image/png");
  assert.equal(range.headers.get("access-control-allow-origin"), "*");
  assert.equal(await range.text(), "PNG");
  const unsatisfiable = await request(baseURL, pathname, { headers: { Range: `bytes=${png.length}-` } });
  assert.equal(unsatisfiable.status, 416);
  const preflight = await request(baseURL, pathname, {
    method: "OPTIONS",
    headers: { ...origin, "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "range" },
  });
  assert.equal(preflight.status, 204);
  assert.equal(preflight.headers.get("access-control-allow-origin"), "*");
  assert.equal(preflight.headers.get("access-control-allow-headers"), "*");

  const directory = pathname.slice(0, pathname.lastIndexOf("/") + 1);
  for (const path of [
    "/files/", "/files/card/", directory, "/files/cards/card.png", "/files/unlisted.txt", `${directory}unlisted.txt`,
    `${directory}..%2F..%2F..%2Fseed.json`,
  ]) {
    assert.equal((await request(baseURL, path)).status, 404, path);
  }
  assert.equal((await request(baseURL, pathname, { method: "PUT", body: "x" })).status, 405);
});

test("Management edits, webhooks, a database file and reset keep the reference to a local file", async (t) => {
  const { directory, seedDirectory } = await workspace(t);
  const payloads = [];
  const receiver = createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    payloads.push(JSON.parse(body));
    res.writeHead(204).end();
  });
  receiver.listen(0, "127.0.0.1");
  await once(receiver, "listening");
  t.after(() => receiver.close());
  const options = {
    seedDirectory,
    databaseFile: join(directory, "state.db"),
    webhooks: [{
      name: "assets", url: `http://127.0.0.1:${receiver.address().port}`,
      topics: ["ContentManagement.Asset.save", "ContentManagement.Asset.publish"],
    }],
  };

  let server = await startFoliolet(t, options);
  let { delivery, management } = createClients(server.baseURL);
  const params = { assetId: "card" };
  const original = await management.asset.get(params);
  const { url } = original.fields.file["en-US"];
  assert.equal(url, (await delivery.getAsset("card")).fields.file.url);

  // Send the URL back with another address of the same server.
  const draft = structuredClone(original);
  draft.fields.title["en-US"] = "Edited card";
  draft.fields.file["en-US"].url = url.replace("127.0.0.1", "localhost");
  draft.fields.file["en-GB"].url = "//example.invalid/card.svg";
  const edited = await management.asset.update(params, draft);
  assert.equal(edited.fields.file["en-US"].url, url);
  const published = await management.asset.publish(params, edited);
  while (payloads.length < 2) await new Promise((resolve) => setTimeout(resolve, 10));
  assert.deepEqual(payloads, [edited, published]);
  assert.equal((await delivery.getAsset("card", { locale: "en-GB" })).fields.file.url, "//example.invalid/card.svg");
  await server.stop();

  server = await startFoliolet(t, options);
  assert.notEqual(new URL(url).origin, server.baseURL.origin);
  ({ delivery, management } = createClients(server.baseURL));
  const asset = await delivery.getAsset("card");
  assert.equal(asset.fields.title, "Edited card");
  assert.equal(asset.fields.file.url, server.baseURL.origin + new URL(url).pathname);
  await assertFile(asset.fields.file.url, png, "image/png");

  const reset = await request(server.baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  const restored = await management.asset.get(params);
  assert.equal(restored.sys.version, original.sys.version);
  assert.equal(restored.fields.title["en-US"], "Card");
  await assertFile(restored.fields.file["en-GB"].url, svg, "image/svg+xml");
});

test("the directory and the public address of local files can be configured", async (t) => {
  const { directory, seedDirectory } = await workspace(t);
  const assetFiles = join(directory, "public");
  await rename(join(seedDirectory, "files"), assetFiles);
  await assert.rejects(startFoliolet(t, { seedDirectory }), /open the directory of asset files/);

  const { baseURL } = await startFoliolet(t, { seedDirectory, assetFiles, publicURL: "https://cms.example:8443/" });
  const url = new URL((await createClients(baseURL).delivery.getAsset("card")).fields.file.url);
  assert.equal(url.origin, "https://cms.example:8443");
  await assertFile(new URL(url.pathname, baseURL), png, "image/png");
});

test("missing files and links out of the directory fail at startup", async (t) => {
  const { directory, seedDirectory } = await workspace(t);
  const file = join(seedDirectory, "files/cards/card.png");
  await rm(file);
  const location = String.raw`assets\[0\]: fields\.file\.en-US\.localFile: .*`;
  await assert.rejects(startFoliolet(t, { seedDirectory }), new RegExp(`${location}no such file`));
  await mkdir(join(directory, "outside"));
  await writeFile(join(directory, "outside/card.png"), png);
  await symlink("../../../outside/card.png", file);
  await assert.rejects(startFoliolet(t, { seedDirectory }), new RegExp(`${location}escapes`));
});
