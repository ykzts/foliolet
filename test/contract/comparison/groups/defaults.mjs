/** Compares the default values of new entries. */
export const defaults = {
  name: "defaults",
  views: ["raw", "sdk"],
  entryNames: ["alpha", "bravo", "charlie", "delta"],
  contentTypeFields: (id, { defaultLocale, fallbackLocale }) => [
    {
      id: "title", name: "Title", type: "Symbol", localized: true, required: true,
      defaultValue: { [defaultLocale]: "Untitled", [fallbackLocale]: "Untitled translated" },
    },
    {
      id: "summary", name: "Summary", type: "Text", localized: true, required: false,
      defaultValue: { [defaultLocale]: "No summary", [fallbackLocale]: null },
    },
    {
      id: "rank", name: "Rank", type: "Integer", localized: false, required: false,
      validations: [{ range: { min: 1, max: 5 } }], defaultValue: { [defaultLocale]: 1 },
    },
    {
      id: "score", name: "Score", type: "Integer", localized: false, required: false,
      validations: [{ range: { min: 1, max: 5 } }], defaultValue: { [defaultLocale]: 9 },
    },
    {
      id: "tags", name: "Tags", type: "Array", localized: false, required: false,
      items: { type: "Symbol" }, defaultValue: { [defaultLocale]: ["go"] },
    },
  ],
  createFields: ({ defaultLocale, fallbackLocale }) => ({
    valid: { score: { [defaultLocale]: 2 } },
    defaultLocaleOnly: { title: { [defaultLocale]: "Bravo" }, summary: { [defaultLocale]: "First summary" } },
    fallbackLocaleOnly: { title: { [fallbackLocale]: "Charlie translated" }, rank: { [defaultLocale]: null } },
    withoutLocales: { title: {}, rank: {} },
    edited: { title: { [defaultLocale]: "Alpha" } },
  }),
  async compare({ read, readDraft, write }, { type, ids, fields, plan }) {
    const create = async (step, id, values) => {
      await write(step, id, (client) => client.createEntry(type, id, values));
      await readDraft(`draft after "${step}"`, id);
    };
    const publish = (step, id) => write(step, id, (client, version) => client.publishEntry(id, version));

    await create("create without most fields", ids.alpha, fields.valid);
    await publish("publish", ids.alpha);
    await read("entry, all locales", (client) => client.readEntry(ids.alpha, { locale: "*" }));
    await read("entry, null instead of the fallback", (client) => (
      client.readEntry(ids.alpha, { locale: plan.fallbackLocale })
    ));
    await write("update without most fields", ids.alpha, (client, version) => (
      client.updateEntry(ids.alpha, version, fields.edited)
    ));
    await readDraft("draft after the update", ids.alpha);

    await create("create with only the default locale", ids.bravo, fields.defaultLocaleOnly);
    await publish("publish an invalid default", ids.bravo);
    await create("create with only another locale and null", ids.charlie, fields.fallbackLocaleOnly);
    await create("create with fields without locales", ids.delta, fields.withoutLocales);
  },
};
