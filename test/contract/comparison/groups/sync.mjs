import { hasInvalidSystemTimestamp } from "../comparator.mjs";

/**
 * Compares the cache that a client builds with synchronizations. The number and
 * the order of the changes in a delta may differ, so only the result counts.
 */
export const sync = {
  name: "sync",
  views: ["raw", "sdk"],
  entryNames: ["alpha", "bravo", "charlie", "delta"],
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
  ],
  createFields({ defaultLocale, fallbackLocale }) {
    const fields = (title, rank) => ({
      title: { [defaultLocale]: title, [fallbackLocale]: `${title} translated` },
      rank: { [defaultLocale]: rank },
    });
    return {
      alpha: fields("Alpha", 1), bravo: fields("Bravo", 2), charlie: fields("Charlie", 3),
      delta: fields("Delta", 4), bravoEdited: fields("Bravo edited", 5),
    };
  },
  async compare({ read, write }, { type, ids, fields }) {
    const own = new Set(Object.values(ids));
    const states = new Map();

    /** Repeated attempts start from the same state, and the last one is kept. */
    async function synchronize(name, options) {
      const results = new Map();
      await read(name, async (client) => {
        const { cache, token } = options ? { cache: new Map() } : states.get(client);
        const { token: next, body, ...outcome } = await client.sync(options ?? { token });
        if (!next) return { ...outcome, body };
        const items = body.items.filter(({ sys }) => own.has(sys.id));
        const updated = applyChanges(cache, items);
        const invalidSyncTimestamps = items.filter(({ sys }) => (
          sys.type.startsWith("Deleted") && hasInvalidSystemTimestamp(sys)
        )).length;
        results.set(client, { cache: updated, token: next });
        return { ...outcome, invalidSyncTimestamps, body: {
          items: [...updated.keys()].sort().map((id) => updated.get(id)),
          ...(options?.limit && body.pageSizes && { paging: describePaging(body.pageSizes, options.limit) }),
        } };
      });
      for (const [client, state] of results) states.set(client, state);
    }
    const publish = (name, step = `publish ${name}`) => write(step, ids[name], (client, version) => (
      client.publishEntry(ids[name], version)
    ));

    for (const name of ["alpha", "bravo", "charlie", "delta"]) {
      await write(`create ${name}`, ids[name], (client) => client.createEntry(type, ids[name], fields[name]));
    }
    for (const name of ["charlie", "alpha", "bravo"]) await publish(name);
    await synchronize("initial, several pages of one content type", {
      initial: true, type: "Entry", content_type: type, limit: 2,
    });
    // Only a synchronization of every type reports deletions, so this one also
    // reads unrelated content. The filter above drops it.
    const everything = { initial: true, limit: 1000 };
    await synchronize("initial", everything);

    await write("edit", ids.bravo, (client, version) => (
      client.updateEntry(ids.bravo, version, fields.bravoEdited)
    ));
    await synchronize("delta after an edit");
    await publish("bravo", "publish the edit");
    await synchronize("delta after publishing the edit");
    await write("unpublish", ids.charlie, (client) => client.unpublishEntry(ids.charlie));
    await publish("delta");
    await synchronize("delta after unpublishing one entry and publishing another");
    await synchronize("delta without changes");

    await read("invalid token", async (client) => {
      const { status, error, mediaType } = await client.sync({ token: "foliolet-invalid-token" });
      return { status, error, mediaType };
    });
    await synchronize("initial after an invalid token", everything);
    await write("unpublish after the recovery", ids.alpha, (client) => client.unpublishEntry(ids.alpha));
    await synchronize("delta after the recovery");
  },
};

function applyChanges(cache, items) {
  const updated = new Map(cache);
  for (const item of items) {
    if (item.sys.type.startsWith("Deleted")) updated.delete(item.sys.id);
    else updated.set(item.sys.id, item);
  }
  return updated;
}

/** Page boundaries may differ as long as the limit applies. */
function describePaging(sizes, limit) {
  return { several: sizes.length > 1, withinLimit: sizes.every((size) => size <= limit) };
}
