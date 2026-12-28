import assert from "node:assert/strict";
import { once } from "node:events";
import { cp, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { createClients, request, startFoliolet } from "./harness.mjs";

const seeds = fileURLToPath(new URL("../../testdata/seeds/", import.meta.url));
const cma = { Accept: "application/vnd.contentful.management.v1+json" };
const topic = (action) => `ContentManagement.Asset.${action}`;
const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
  "base64",
);

function sdkError(name, status) {
  return (error) => {
    assert.equal(error.name, name);
    assert.equal(JSON.parse(error.message).status, status);
    return true;
  };
}

async function listen(t, handler) {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => server.close());
  return `http://127.0.0.1:${server.address().port}`;
}

test("asset edits reach the linked entry only through publication and never fetch the image", async (t) => {
  const imageRequests = [];
  const imageHost = await listen(t, (req, res) => {
    imageRequests.push(req.url);
    res.writeHead(200, { "Content-Type": "image/png" }).end(png);
  });
  const events = [];
  const receiver = await listen(t, async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    events.push({ topic: req.headers["x-contentful-topic"], payload: JSON.parse(body) });
    res.writeHead(204).end();
  });

  // Serve the seeded image from a local host that records every request.
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-asset-"));
  t.after(() => rm(seedDirectory, { recursive: true, force: true }));
  await cp(join(seeds, "editorial"), seedDirectory, { recursive: true });
  const manifest = JSON.parse(await readFile(join(seedDirectory, "seed.json"), "utf8"));
  manifest.assets[0].fields.file["en-US"].url = `${imageHost}/river.png`;
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify(manifest));

  const { baseURL } = await startFoliolet(t, {
    seedDirectory,
    webhooks: [{
      name: "assets", url: receiver,
      topics: ["save", "publish", "unpublish", "delete"].map(topic),
    }],
  });
  const { delivery, management } = createClients(baseURL, { space: "editorial" });
  const params = { assetId: "river" };
  const linkedImage = async () => (
    (await delivery.withoutUnresolvableLinks.getEntry("river-walk")).fields.image
  );
  async function checkDelivery(title, fileName, revision) {
    const asset = await delivery.getAsset("river");
    assert.equal(asset.fields.title, title);
    assert.equal(asset.fields.file.fileName, fileName);
    assert.equal(asset.sys.revision, revision);
    assert.deepEqual(asset.metadata, { tags: [], concepts: [] });
    assert.deepEqual((await delivery.getAssets()).items, [asset]);
    assert.deepEqual(await linkedImage(), asset);
  }
  await checkDelivery("River path", "river.png", 1);

  const original = await management.asset.get(params);
  assert.deepEqual(original.metadata, { tags: [], concepts: [] });
  const draft = structuredClone(original);
  draft.fields.title["en-US"] = "River at dusk";
  draft.fields.file["en-US"] = {
    url: `${imageHost}/dusk.png`, fileName: "dusk.png", contentType: "image/png",
    details: { size: png.length, image: { width: 1, height: 1 } },
  };
  const edited = await management.asset.update(params, draft);
  assert.equal(edited.sys.version, original.sys.version + 1);
  assert.deepEqual(edited.fields, draft.fields);
  await assert.rejects(management.asset.update(params, original), sdkError("VersionMismatch", 409));
  await assert.rejects(management.asset.publish(params, original), sdkError("VersionMismatch", 409));
  await assert.rejects(management.asset.delete(params), sdkError("Conflict", 409));
  assert.deepEqual(await management.asset.get(params), edited);
  await checkDelivery("River path", "river.png", 1);

  const entry = await management.entry.get({ entryId: "river-walk" });
  const published = await management.asset.publish(params, edited);
  assert.equal(published.sys.publishedVersion, edited.sys.version);
  assert.equal(published.sys.publishedCounter, 2);
  await checkDelivery("River at dusk", "dusk.png", 2);
  assert.deepEqual(await management.entry.get({ entryId: "river-walk" }), entry);

  const unpublished = await management.asset.unpublish(params);
  assert.equal(unpublished.sys.publishedVersion, undefined);
  assert.deepEqual(unpublished.fields, draft.fields);
  await assert.rejects(delivery.getAsset("river"), sdkError("NotFound", 404));
  assert.equal((await delivery.getAssets()).total, 0);
  assert.equal(await linkedImage(), undefined);

  const deleted = await request(baseURL, "/spaces/editorial/environments/main/assets/river", {
    method: "DELETE", headers: { ...cma, "X-Contentful-Version": String(unpublished.sys.version) },
  });
  assert.equal(deleted.status, 204);
  await assert.rejects(management.asset.get(params), sdkError("NotFound", 404));
  const outcome = await request(baseURL, `/__foliolet/deliveries/${deleted.headers.get("x-foliolet-event")}?wait_ms=3000`);
  assert.equal((await outcome.json()).outcome, "success");
  assert.deepEqual(events.map((event) => event.topic), ["save", "publish", "unpublish", "delete"].map(topic));
  assert.deepEqual(events[0].payload.metadata, { tags: [], concepts: [] });
  assert.deepEqual(events[1].payload, published);
  for (const { payload } of events.slice(2)) {
    assert.deepEqual(Object.keys(payload), ["sys"]);
    assert.equal(payload.sys.type, "DeletedAsset");
    assert.equal(payload.sys.id, "river");
  }

  const reset = await request(baseURL, "/__foliolet/reset", {
    method: "POST", headers: { "X-Foliolet-Control": "reset" },
  });
  assert.equal(reset.status, 204);
  assert.deepEqual(await management.asset.get(params), original);
  await checkDelivery("River path", "river.png", 1);

  assert.deepEqual(imageRequests, []);
  // Confirm that the recorder would have seen a fetch of the delivered URL.
  const image = await fetch((await delivery.getAsset("river")).fields.file.url);
  assert.deepEqual(Buffer.from(await image.arrayBuffer()), png);
  assert.deepEqual(imageRequests, ["/river.png"]);
});

test("assets are created with both ID modes and share IDs with entries independently", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: join(seeds, "populated") });
  const { delivery, management } = createClients(baseURL, { managementType: "legacy" });
  const environment = await (await management.getSpace("fixtures")).getEnvironment("main");
  const fields = {
    title: { "en-US": "Local image" },
    file: { "en-US": { url: "//example.invalid/local.png", fileName: "local.png", contentType: "image/png" } },
  };
  const generated = await environment.createAsset({ fields });
  assert.match(generated.sys.id, /^[A-Za-z0-9_.-]+$/);
  assert.equal(generated.sys.type, "Asset");
  assert.equal(generated.sys.contentType, undefined);
  assert.deepEqual((await environment.getAssets()).items.map((asset) => asset.sys.id).sort(), [
    generated.sys.id, "intro",
  ].sort());

  // The draft entry shares this ID and must not change with the asset.
  const entry = await environment.getEntry("draft");
  const asset = await environment.createAssetWithId("draft", { fields });
  assert.equal(asset.sys.version, 1);
  await assert.rejects(environment.createAssetWithId("draft", { fields }), sdkError("VersionMismatch", 409));
  const published = await asset.publish();
  assert.equal(published.sys.publishedCounter, 1);
  assert.equal((await delivery.getAsset("draft")).fields.file.fileName, "local.png");
  await assert.rejects(delivery.getEntry("draft"), { message: "The resource could not be found." });
  await (await published.unpublish()).delete();
  await assert.rejects(environment.getAsset("draft"), sdkError("NotFound", 404));
  assert.deepEqual((await environment.getEntry("draft")).toPlainObject(), entry.toPlainObject());

  const seeded = await environment.getAsset("intro");
  const edit = await environment.getEntry("intro");
  for (const code of ["en-US", "en-GB", "fr-CA"]) edit.fields.title[code] = "Edited entry";
  await (await edit.update()).publish();
  assert.equal((await delivery.getEntry("intro")).sys.revision, 2);
  assert.equal((await delivery.getAsset("intro")).sys.revision, 1);
  assert.deepEqual((await environment.getAsset("intro")).toPlainObject(), seeded.toPlainObject());
});

test("unsupported upload, processing and file-less publication requests are rejected", async (t) => {
  const { baseURL } = await startFoliolet(t, { seedDirectory: join(seeds, "populated") });
  const { management } = createClients(baseURL);
  const file = { fileName: "remote.png", contentType: "image/png" };
  const rejected = (pattern) => (error) => {
    sdkError("BadRequest", 400)(error);
    assert.match(JSON.parse(error.message).message, pattern);
    return true;
  };
  await assert.rejects(management.asset.create({}, {
    fields: { title: {}, file: { "en-US": { ...file, upload: "https://example.invalid/remote.png" } } },
  }), rejected(/file\.en-US\.upload/));
  await assert.rejects(management.asset.createFromFiles({}, {
    fields: { title: {}, description: {}, file: { "en-US": { ...file, file: "bytes" } } },
  }), rejected(/uploads are not supported/));
  await assert.rejects(management.upload.create({}, { file: "x".repeat(1 << 20) }), rejected(/uploads are not supported/));
  const intro = await management.asset.get({ assetId: "intro" });
  await assert.rejects(management.asset.processForAllLocales({}, intro), rejected(/processing is not supported/));
  assert.equal((await management.asset.getMany({})).total, 1);

  const empty = await management.asset.create({}, { fields: { title: { "en-US": "No file" } } });
  await assert.rejects(management.asset.publish({ assetId: empty.sys.id }, empty), (error) => {
    sdkError("ValidationFailed", 422)(error);
    assert.deepEqual(JSON.parse(error.message).details.errors.map((item) => item.path), [["fields", "file", "en-US"]]);
    return true;
  });
  await assert.rejects(management.asset.publish({ assetId: "intro", locales: ["en-US"] }, intro), rejected(/empty request body/));
});
