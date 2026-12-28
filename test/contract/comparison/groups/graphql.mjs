const link = (id) => ({ sys: { type: "Link", linkType: "Entry", id } });

/** Compares GraphQL data together with errors. There is no official SDK for GraphQL. */
export const graphql = {
  name: "graphql",
  views: ["raw"],
  entryNames: ["alpha", "bravo", "charlie", "delta"],
  contentTypeFields: (id) => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "rank", name: "Rank", type: "Integer", localized: false, required: false },
    { id: "featured", name: "Featured", type: "Boolean", localized: false, required: false },
    {
      id: "related", name: "Related", type: "Link", linkType: "Entry", localized: false, required: false,
      validations: [{ linkContentType: [id] }],
    },
    { id: "note", name: "Note", type: "Symbol", localized: false, required: false, disabled: true },
  ],
  createFields({ defaultLocale, fallbackLocale }, ids) {
    const fields = (title, rank, featured, related) => ({
      title: { [defaultLocale]: title },
      rank: { [defaultLocale]: rank },
      featured: { [defaultLocale]: featured },
      note: { [defaultLocale]: `Note of ${title}` },
      ...(related && { related: { [defaultLocale]: link(related) } }),
    });
    const alpha = fields("Alpha", 1, true, ids.bravo);
    alpha.title[fallbackLocale] = "Alpha translated";
    return {
      alpha, bravo: fields("Bravo", 2, true),
      // Links to an entry that is not published yet.
      charlie: fields("Charlie", 3, false, ids.delta),
      delta: fields("Delta", 4, false), bravoEdited: fields("Bravo edited", 5, true),
    };
  },
  async compare({ read, write }, { type, ids, fields, plan }) {
    const root = rootField(type);
    const query = (name, document, variables) => read(name, (client) => (
      client.queryGraphQL(document, variables)
    ));
    const publish = (name, step = `publish ${name}`) => write(step, ids[name], (client, version) => (
      client.publishEntry(ids[name], version)
    ));
    const list = `query List($locale: String) {
  entries: ${root}Collection(locale: $locale, order: rank_DESC) {
    total skip limit items { sys { id } title rank featured related { sys { id } title } }
  }
}`;
    const detail = `query Detail($id: String!) {
  entry: ${root}(id: $id) { sys { id firstPublishedAt publishedAt } title related { sys { id } title } }
}`;

    for (const name of ["alpha", "bravo", "charlie", "delta"]) {
      await write(`create ${name}`, ids[name], (client) => client.createEntry(type, ids[name], fields[name]));
    }
    for (const name of ["bravo", "alpha", "charlie"]) await publish(name);

    await query("list with an unresolved link", list, {});
    await query("list, locale fallback", list, { locale: plan.fallbackLocale });
    await query("list, filter and paging", `query Page($featured: Boolean, $skip: Int, $limit: Int) {
  entries: ${root}Collection(where: { featured: $featured }, order: rank_ASC, skip: $skip, limit: $limit) {
    total skip limit items { sys { id } title }
  }
}`, { featured: true, skip: 1, limit: 1 });
    await query("entry with a link", detail, { id: ids.alpha });
    await query("entry with an unresolved link", detail, { id: ids.charlie });
    await query("disabled field", `{ entry: ${root}(id: "${ids.alpha}") { note } }`);
    await query("unpublished entry", detail, { id: ids.delta });
    await query("missing entry", detail, { id: `${type}-missing` });
    await query("unknown field", `{ entry: ${root}(id: "${ids.alpha}") { missing } }`);
    await query("missing variable", detail, {});
    await query("unknown locale", list, { locale: "xx-YY" });
    await query("one valid and one invalid argument", `{
  valid: ${root}(id: "${ids.alpha}") { title }
  invalid: ${root}(id: "${ids.alpha}", locale: "xx-YY") { title }
}`);

    await write("edit", ids.bravo, (client, version) => (
      client.updateEntry(ids.bravo, version, fields.bravoEdited)
    ));
    await query("list after an edit", list, {});
    await publish("bravo", "publish the edit");
    await publish("delta");
    await query("list after publications", list, {});
    await query("entry with a resolved link", detail, { id: ids.charlie });
    await write("unpublish", ids.bravo, (client) => client.unpublishEntry(ids.bravo));
    await query("entry after unpublishing the linked entry", detail, { id: ids.alpha });
    await query("list after unpublishing", list, {});
  },
};

/** The query field of a content type, whose ID separates words with dashes. */
function rootField(id) {
  return id.replace(/-(\w)/g, (_, letter) => letter.toUpperCase());
}
