/** Compares what Preview and Delivery return at each step of an editorial cycle. */
export const preview = {
  name: "preview",
  views: ["raw", "sdk"],
  needsPreview: true,
  entryNames: ["alpha", "bravo"],
  assetNames: ["portrait"],
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
    { id: "related", name: "Related", type: "Link", linkType: "Entry", localized: false, required: false },
    { id: "image", name: "Image", type: "Link", linkType: "Asset", localized: false, required: false },
    { id: "missingImage", name: "Missing image", type: "Link", linkType: "Asset", localized: false, required: false },
    { id: "note", name: "Note", type: "Symbol", localized: false, required: false, disabled: true },
  ],
  createFields({ defaultLocale, fallbackLocale }, ids) {
    const related = { sys: { type: "Link", linkType: "Entry", id: ids.bravo } };
    const alpha = (title, translation, rank) => ({
      title: { [defaultLocale]: title, [fallbackLocale]: translation },
      rank: { [defaultLocale]: rank },
      related: { [defaultLocale]: related },
      note: { [defaultLocale]: `Note of ${title}` },
    });
    return {
      alpha: alpha("Alpha", "Alpha translated", 1),
      alphaEdited: alpha("Alpha edited", "Alpha edited and translated", 2),
      bravo: {
        title: { [defaultLocale]: "Bravo" }, rank: { [defaultLocale]: 3 },
        image: { [defaultLocale]: { sys: { type: "Link", linkType: "Asset", id: ids.portrait } } },
        missingImage: { [defaultLocale]: { sys: { type: "Link", linkType: "Asset", id: `${ids.portrait}-missing` } } },
      },
      portrait: { title: { [defaultLocale]: "Portrait" } },
    };
  },
  async compare({ read, write }, { type, ids, fields, plan }) {
    async function readBoth(when) {
      for (const [label, api] of [["Preview", "preview"], ["Delivery", "delivery"]]) {
        await read(`${label} entry ${when}`, (client) => client.readEntry(ids.alpha, {}, api));
        // The linked entry is not among the items, so it has to be included.
        await read(`${label} list with a link ${when}`, (client) => client.readEntries({
          content_type: type, "sys.id": ids.alpha,
        }, api));
      }
    }
    const create = (name) => write(`create ${name}`, ids[name], (client) => (
      client.createEntry(type, ids[name], fields[name])
    ));
    const publish = (name, step = `publish ${name}`) => write(step, ids[name], (client, version) => (
      client.publishEntry(ids[name], version)
    ));

    await write("create a draft asset", ids.portrait, (client) => client.createAsset(ids.portrait, fields.portrait));
    await create("bravo");
    await create("alpha");
    await readBoth("before the first publication");
    await publish("alpha");
    await readBoth("after the first publication");
    await publish("bravo");
    await readBoth("after publishing the linked entry");
    for (const [label, api] of [["Preview", "preview"], ["Delivery", "delivery"]]) {
      await read(`${label} assets linked at the last include level`, (client) => client.readEntries({
        content_type: type, "sys.id": ids.alpha, include: 1, select: "sys,fields.related",
      }, api));
    }

    await write("edit", ids.alpha, (client, version) => (
      client.updateEntry(ids.alpha, version, fields.alphaEdited)
    ));
    await readBoth("after an edit");
    for (const [label, api] of [["Preview", "preview"], ["Delivery", "delivery"]]) {
      const list = (name, query) => read(`${label} list, ${name}`, (client) => (
        client.readEntries({ content_type: type, ...query }, api)
      ));
      await list("locale fallback", { locale: plan.fallbackLocale, order: "sys.id" });
      await list("all locales", { locale: "*", order: "sys.id", include: 0 });
      await list("filter on an edited value", { "fields.rank": 2 });
      await list("order by an edited value", { order: "-fields.rank" });
    }
    await publish("alpha", "publish the edit");
    await readBoth("after publishing the edit");

    await write("unpublish", ids.alpha, (client) => client.unpublishEntry(ids.alpha));
    await readBoth("after unpublishing");
    await write("delete", ids.alpha, (client) => client.deleteEntry(ids.alpha));
    await readBoth("after deletion");
  },
};
