import { setTimeout as delay } from "node:timers/promises";
import { OperationalError, callRemote, createRawClient, createSDKClient } from "./clients.mjs";
import { collectStrings, compareOutcomes } from "./comparator.mjs";
import { assetURLs } from "./groups/asset-urls.mjs";
import { defaults } from "./groups/defaults.mjs";
import { graphql } from "./groups/graphql.mjs";
import { ordering } from "./groups/ordering.mjs";
import { preview } from "./groups/preview.mjs";
import { search } from "./groups/search.mjs";
import { sync } from "./groups/sync.mjs";
import { validation } from "./groups/validation.mjs";
import { webhooks } from "./groups/webhooks.mjs";

const views = { raw: createRawClient, sdk: createSDKClient };
const entryNames = ["alpha", "bravo", "charlie", "delta", "echo"];

const entries = {
  name: "entries",
  views: ["raw", "sdk"],
  entryNames,
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "summary", name: "Summary", type: "Text", localized: true, required: false },
    { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
  ],
  createFields: entryFields,
  compare: compareEntries,
};

/**
 * The scenario groups by name. Each uses its own content type and entries for
 * every view, so a run can select any of them.
 */
export const groups = new Map(
  [entries, preview, sync, graphql, validation, defaults, webhooks, ordering, search].map((group) => [group.name, group]),
);
groups.set(assetURLs.name, assetURLs);

/** The synthetic resources of a run. Each view uses its own content type. The plan has the locales. */
export function planResources(run, plan, selected = ["entries"]) {
  const plans = selected.map((name) => groups.get(name)).flatMap((group) => group.views.map((view) => {
    const id = group === entries ? `${run}-${view}` : `${run}-${group.name}-${view}`;
    return {
      group,
      view,
      contentType: {
        id,
        name: `Foliolet comparison ${group === entries ? "" : `${group.name} `}${view}`,
        displayField: "title",
        fields: group.contentTypeFields(id, plan),
      },
      ids: Object.fromEntries([...group.entryNames, ...(group.assetNames ?? [])]
        .map((name) => [name, `${id}-${name}`])),
    };
  }));
  return {
    plans,
    contentTypes: plans.map(({ contentType }) => contentType),
    entryIDs: plans.flatMap(({ group, ids }) => group.entryNames.map((name) => ids[name])),
    assetIDs: plans.flatMap(({ group, ids }) => (group.assetNames ?? []).map((name) => ids[name])),
  };
}

/** Runs every scenario in lockstep against both services. */
export async function runScenarios({ local, remote, plans, plan, receiver, timing, signal, onResult }) {
  for (const { group, view, contentType, ids } of plans) {
    const fields = group.createFields(plan, ids);
    const known = collectStrings([fields, ids, contentType, plan]);
    const pair = createPair({
      local: views[view](local), remote: views[view](remote), known, timing, signal,
      onResult: ({ name, ...result }) => onResult({
        view, name: group === entries ? name : `${group.name}, ${name}`, ...result,
      }),
    });
    await group.compare(pair, { type: contentType.id, ids, fields, plan, receiver });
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
  await list("select metadata", { order: "sys.id", select: "sys.id,metadata" });
  await list("select tags", { order: "sys.id", select: "sys.id,metadata.tags" });
  await list("select concepts", { order: "sys.id", select: "sys.id,metadata.concepts" });
  await list("select without metadata", { order: "sys.id", select: "sys.id,fields.title" });
  await read("list, select metadata without a content type", (client) => (
    client.readEntries({ "sys.id": ids.alpha, select: "metadata" })
  ));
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

  // Contentful does not document a publication without a version. This entry is
  // last, so that a difference does not affect the other scenarios.
  await write("edit without a version", ids.echo, (client) => (
    client.updateEntry(ids.echo, undefined, fields.charlie)
  ));
  await readDraft("read the draft after an edit without a version", ids.echo);
  await write("publish without a version", ids.echo, (client) => client.publishEntry(ids.echo));
}

/**
 * Pairs the clients of both services. Every service continues with the versions
 * that it returned itself, so one difference does not cause others.
 */
function createPair({ local, remote, known, timing, signal, onResult }) {
  const versions = { local: new Map(), remote: new Map() };
  let lastWrite = Date.now();

  /**
   * Compares a Management operation. Contentful applies it immediately. Returns
   * whether the local service accepted it.
   */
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
    return !expected.error;
  }

  async function write(name, id, operation) {
    const accepted = await manage(name, id, operation);
    lastWrite = Date.now();
    return accepted;
  }

  const readDraft = (name, id) => manage(name, id, (client) => client.readDraft(id), { read: true });

  // A stale search index can agree with a correct empty result. Give indexing
  // its full post-write window before comparing search results for the phase.
  async function waitForIndexing() {
    await delay(Math.max(0, lastWrite + timing.settleAfterWrite - Date.now()), undefined, { signal });
  }

  /**
   * Compares a read of published content. Publications reach the read APIs with
   * a delay, so a difference counts only if it persists.
   */
  async function read(name, operation) {
    signal?.throwIfAborted();
    const expected = await operation(local);
    const deadline = Math.max(Date.now() + timing.settle, lastWrite + timing.settleAfterWrite);
    for (;;) {
      const actual = await callRemote(() => operation(remote), { read: true, pause: timing.pause });
      const differences = compareOutcomes(expected, actual, known);
      if (!differences.length || Date.now() >= deadline) {
        onResult({ name, differences });
        return;
      }
      await delay(timing.interval, undefined, { signal });
    }
  }

  /**
   * Compares Webhook deliveries, which arrive at any time and in any order.
   * Waits until both services delivered the expected number of events without a
   * difference, and then a little longer for events that should not exist.
   */
  async function receive(receiver, ids, expected) {
    const deadline = Date.now() + timing.settleAfterWrite;
    let total;
    let changed;
    for (;;) {
      signal?.throwIfAborted();
      const results = receiver.pair(ids).map(({ name, local, remote }) => (
        { name, differences: compareOutcomes(local, remote, known) }
      ));
      if (receiver.count() !== total) {
        total = receiver.count();
        changed = Date.now();
      }
      const complete = results.length >= expected && results.every(({ differences }) => !differences.length);
      if ((complete && Date.now() - changed >= timing.settle) || Date.now() >= deadline) {
        for (const result of results) onResult({ ...result, view: "webhook" });
        if (results.length < expected) {
          throw new OperationalError(`Neither service delivered ${expected - results.length} of ${expected} events.`);
        }
        return;
      }
      await delay(timing.interval, undefined, { signal });
    }
  }

  return { read, readDraft, write, waitForIndexing, receive };
}
