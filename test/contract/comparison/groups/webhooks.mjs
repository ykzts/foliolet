/** Compares the events that both services deliver to the receiver of the run. */
export const webhooks = {
  name: "webhooks",
  views: ["raw"],
  entryNames: ["alpha", "bravo"],
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
  ],
  createFields({ defaultLocale, fallbackLocale }) {
    const fields = (title, rank) => ({
      title: { [defaultLocale]: title, [fallbackLocale]: `${title} translated` },
      rank: { [defaultLocale]: rank },
    });
    return { alpha: fields("Alpha", 1), bravo: fields("Bravo", 2), alphaEdited: fields("Alpha edited", 3) };
  },
  async compare(pair, { type, ids, fields, receiver }) {
    let accepted = 0;
    const write = async (...args) => {
      if (await pair.write(...args)) accepted++;
    };
    const { alpha, bravo } = ids;
    await write("create alpha", alpha, (client) => client.createEntry(type, alpha, fields.alpha));
    await write("create bravo", bravo, (client) => client.createEntry(type, bravo, fields.bravo));
    await write("publish", alpha, (client, version) => client.publishEntry(alpha, version));
    await write("edit", alpha, (client, version) => client.updateEntry(alpha, version, fields.alphaEdited));
    // Rejected operations must not send an event.
    await write("edit with a stale version", alpha, (client, version) => (
      client.updateEntry(alpha, version - 1, fields.alpha)
    ));
    await write("publish the edit", alpha, (client, version) => client.publishEntry(alpha, version));
    await write("delete while published", alpha, (client) => client.deleteEntry(alpha));
    await write("unpublish", alpha, (client) => client.unpublishEntry(alpha));
    await write("delete", alpha, (client) => client.deleteEntry(alpha));
    await pair.receive(receiver, ids, accepted);
  },
};
