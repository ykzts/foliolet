import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { coverPath } from "./foliolet.mjs";

const app = "http://127.0.0.1:3000";
const mode = process.argv[2];
assert.ok(
  mode === undefined || mode === "--preview-enabled",
  "Usage: npm run smoke [-- --preview-enabled]",
);

async function get(path) {
  const response = await fetch(new URL(path, app), {
    redirect: "error",
    signal: AbortSignal.timeout(30_000),
  });
  assert.equal(response.status, 200, path);
  return response;
}

async function checkView(path, preview) {
  const html = await (await get(path)).text();
  const titles = [...html.matchAll(/<h2>([^<]+)<\/h2>/g)].map((match) => match[1]);
  assert.deepEqual(titles.sort(), preview
    ? ["Hill trail guide (unpublished edit)", "Weekend itinerary (draft)"]
    : ["Hill trail guide"]);
  const image = html.match(/<img[^>]+\bsrc="([^"]+)"/)?.[1];
  assert.equal(image, coverPath, `Expected the linked cover on ${path}`);
  const response = await get(image);
  assert.equal(response.headers.get("content-type"), "image/png");
  assert.deepEqual(
    Buffer.from(await response.arrayBuffer()),
    await readFile(new URL("./seed/files/cover.png", import.meta.url)),
  );
}

await checkView("/", false);
await checkView("/?preview=1", mode === "--preview-enabled");
console.log(`Published view, preview ${mode ? "opt-in" : "guard"}, and linked image passed.`);
