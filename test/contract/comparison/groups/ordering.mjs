const entryNames = ["Banana", "apple", "item_1", "item0", "item.1", "item-1"];

/** Compares REST collation on Delivery and Preview with a scoped set of IDs. */
export const ordering = {
  name: "ordering",
  views: ["raw"],
  needsPreview: true,
  entryNames,
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: false, required: true },
  ],
  createFields({ defaultLocale }) {
    return Object.fromEntries(entryNames.map((name) => [name, { title: { [defaultLocale]: name } }]));
  },
  async compare({ read, write }, { type, ids, fields }) {
    for (const name of entryNames) {
      const id = ids[name];
      await write(`create ${name}`, id, (client) => client.createEntry(type, id, fields[name]));
      await write(`publish ${name}`, id, (client, version) => client.publishEntry(id, version));
    }
    for (const api of ["delivery", "preview"]) {
      for (const order of ["sys.id", "-sys.id"]) {
        for (let skip = 0; skip < entryNames.length; skip += 2) {
          await read(`${api}, ${order}, offset ${skip}`, (client) => client.readEntries({
            content_type: type, include: 0, order, skip, limit: 2,
          }, api));
        }
      }
      for (const order of ["fields.title", "-fields.title"]) {
        await read(`${api}, Symbol order ${order}`, (client) => client.readEntries({
          content_type: type, include: 0, order,
        }, api));
      }
    }
  },
};
