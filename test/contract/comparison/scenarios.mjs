import { setTimeout as delay } from "node:timers/promises";
import { callRemote, createRawClient, createSDKClient } from "./clients.mjs";
import { collectStrings, compareOutcomes } from "./comparator.mjs";

const views = [
  { view: "raw", createClient: createRawClient },
  { view: "sdk", createClient: createSDKClient },
];
const entryNames = ["alpha", "bravo", "charlie", "delta", "echo"];

/** The synthetic resources of a run. Each view uses its own content type. */
export function planResources(run) {
  const plans = views.map(({ view, createClient }) => ({
    view,
    createClient,
    contentType: {
      id: `${run}-${view}`,
      name: `Foliolet comparison ${view}`,
      displayField: "title",
      fields: [
        { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
        { id: "summary", name: "Summary", type: "Text", localized: true, required: false },
        { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
      ],
    },
    ids: Object.fromEntries(entryNames.map((name) => [name, `${run}-${view}-${name}`])),
  }));
  return {
    plans,
    contentTypes: plans.map(({ contentType }) => contentType),
    entryIDs: plans.flatMap(({ ids }) => Object.values(ids)),
  };
}

/** Runs every scenario in lockstep against both services. */
export async function runScenarios({ local, remote, plans, plan, timing, signal, onResult }) {
  for (const { view, createClient, contentType, ids } of plans) {
    const fields = entryFields(plan);
    const known = collectStrings([fields, ids, contentType, plan]);
    const pair = createPair({
      local: createClient(local), remote: createClient(remote), known, timing, signal,
      onResult: (result) => onResult({ view, ...result }),
    });
    await compareEntries(pair, { type: contentType.id, ids, fields, plan });
  }
}

function entryFields({ defaultLocale, fallbackLocale }) {
  const title = (value, translation) => ({
    title: { [defaultLocale]: value, ...(translation && { [fallbackLocale]: translation }) },
  });
  const summary = (value) => ({ summary: { [defaultLocale]: value } });
  const rank = (value) => ({ rank: { [defaultLocale]: value } });
  return {
    alpha: { ...title("Alpha", "Alpha translated"), ...summary("First summary"), ...rank(2) },
    bravo: { ...title("Bravo"), ...rank(1) },
    charlie: { ...title("Charlie", "Charlie translated"), ...rank(2) },
    delta: { ...title("Delta") },
    echo: { ...title("Echo draft"), ...rank(3) },
    charlieEdited: { ...title("Charlie edited", "Charlie edited and translated"), ...rank(4) },
  };
}

async function compareEntries({ read, readDraft, write }, { type, ids, fields, plan }) {
  const list = (name, query) => read(`list, ${name}`, (client) => (
    client.readEntries({ content_type: type, ...query })
  ));

  for (const name of entryNames) {
    await write(`create ${name}`, ids[name], (client) => client.createEntry(type, ids[name], fields[name]));
  }
  // The publication order differs from the creation order and from the ID order.
  for (const name of ["charlie", "alpha", "delta", "bravo"]) {
    await write(`publish ${name}`, ids[name], (client, version) => client.publishEntry(ids[name], version));
  }

  await list("default order");
  await list("first page in default order", { limit: 2 });
  await list("second page in default order", { limit: 2, skip: 2 });
  await list("page after the last entry", { limit: 2, skip: 10 });
  await list("empty page", { limit: 0 });
  await list("ordered by ID", { order: "sys.id" });
  await list("ordered by a field with ties and a missing value", { order: "fields.rank" });
  await list("descending order by the same field", { order: "-fields.rank" });

  await list("explicit default locale", { locale: plan.defaultLocale });
  await list("locale fallback", { locale: plan.fallbackLocale });
  await list("all locales", { locale: "*" });
  await list("filter on a translated value", {
    locale: plan.fallbackLocale, "fields.title": "Alpha translated",
  });
  await list("filter on a value from the fallback", {
    locale: plan.fallbackLocale, "fields.title": "Bravo",
  });
  await read("entry, locale fallback", (client) => client.readEntry(ids.alpha, { locale: plan.fallbackLocale }));

  await list("unknown locale", { locale: "xx-YY" });
  await list("limit above the maximum", { limit: 1001 });
  await list("negative limit", { limit: -1 });
  await list("negative skip", { skip: -1 });
  await list("unknown option", { unknown: "value" });
  await list("unknown operator", { "fields.rank[near]": 1 });
  await list("filter on an undeclared field", { "fields.missing": "value" });
  await list("value filter on a Text field", { "fields.summary": "First summary" });
  await list("order by an undeclared field", { order: "fields.missing" });
  await read("list, field filter without a content type", (client) => client.readEntries({
    "fields.title": "Alpha",
  }));
  await list("unknown content type", { content_type: `${type}-missing` });
  await read("entry, unpublished draft", (client) => client.readEntry(ids.echo));

  const id = ids.charlie;
  const published = (when) => read(`entry, ${when}`, (client) => client.readEntry(id));
  await write("edit", id, (client, version) => client.updateEntry(id, version, fields.charlieEdited));
  await readDraft("read the draft", id);
  await published("after the edit");
  await list("default order after the edit");
  await write("edit with a stale version", id, (client, version) => (
    client.updateEntry(id, version - 1, fields.charlie)
  ));
  await write("publish the edit", id, (client, version) => client.publishEntry(id, version));
  await published("after publishing the edit");
  await list("default order after publishing the edit");
  await write("delete while published", id, (client) => client.deleteEntry(id));
  await write("unpublish", id, (client) => client.unpublishEntry(id));
  await published("after unpublishing");
  await list("default order after unpublishing");
  await write("unpublish again", id, (client) => client.unpublishEntry(id));
  await readDraft("read the unpublished draft", id);
  await write("delete", id, (client) => client.deleteEntry(id));
  await readDraft("read after deletion", id);
}

/**
 * Pairs the clients of both services. Every service continues with the versions
 * that it returned itself, so one difference does not cause others.
 */
function createPair({ local, remote, known, timing, signal, onResult }) {
  const versions = { local: new Map(), remote: new Map() };
  let unsettled = false;

  /** Compares a Management operation. Contentful applies it immediately. */
  async function manage(name, id, operation, options) {
    signal?.throwIfAborted();
    const expected = await operation(local, versions.local.get(id));
    const actual = await callRemote(
      () => operation(remote, versions.remote.get(id)), { ...options, pause: timing.pause },
    );
    for (const [side, { body }] of Object.entries({ local: expected, remote: actual })) {
      if (body?.sys?.version) versions[side].set(id, body.sys.version);
    }
    onResult({ name, differences: compareOutcomes(expected, actual, known) });
  }

  async function write(name, id, operation) {
    unsettled = true;
    await manage(name, id, operation);
  }

  const readDraft = (name, id) => manage(name, id, (client) => client.readDraft(id), { read: true });

  /**
   * Compares a Delivery read. Publications reach the Delivery API with a delay,
   * so a difference counts only if it persists.
   */
  async function read(name, operation) {
    signal?.throwIfAborted();
    const expected = await operation(local);
    const deadline = Date.now() + (unsettled ? timing.settleAfterWrite : timing.settle);
    for (;;) {
      const actual = await callRemote(() => operation(remote), { read: true, pause: timing.pause });
      const differences = compareOutcomes(expected, actual, known);
      if (!differences.length || Date.now() >= deadline) {
        unsettled = false;
        onResult({ name, differences });
        return;
      }
      await delay(timing.interval, undefined, { signal });
    }
  }

  return { read, readDraft, write };
}
