/** Compares rejected drafts and publications, and what they leave unchanged. */
export const validation = {
  name: "validation",
  views: ["raw", "sdk"],
  entryNames: ["alpha", "bravo", "charlie"],
  contentTypeFields: () => [
    {
      id: "title", name: "Title", type: "Symbol", localized: false, required: true,
      validations: [{ size: { min: 2, max: 20 } }],
    },
    {
      id: "rank", name: "Rank", type: "Integer", localized: false, required: false,
      validations: [{ range: { min: 1, max: 5 } }],
    },
    {
      id: "category", name: "Category", type: "Symbol", localized: false, required: false,
      validations: [{ in: ["news", "guide"] }],
    },
    {
      id: "tags", name: "Tags", type: "Array", localized: false, required: false,
      items: { type: "Symbol", validations: [{ in: ["go", "web"] }] },
      validations: [{ size: { max: 2 } }],
    },
  ],
  createFields({ defaultLocale }) {
    const fields = (values) => Object.fromEntries(
      Object.entries(values).map(([name, value]) => [name, { [defaultLocale]: value }]),
    );
    const valid = { title: "Alpha", rank: 1, category: "news", tags: ["go"] };
    return {
      valid: fields(valid),
      undeclared: fields({ ...valid, missing: "value" }),
      wrongTypes: fields({ title: 1, rank: "high", category: "news", tags: ["go", 2] }),
      outsideLimits: fields({ title: "A", rank: 9, category: "other", tags: ["go", "other", "web"] }),
      withoutTitle: fields({ rank: 2 }),
      corrected: fields({ title: "Alpha corrected", rank: 5, category: "guide", tags: ["go", "web"] }),
    };
  },
  async compare({ read, readDraft, write }, { type, ids, fields }) {
    const { alpha, bravo, charlie } = ids;
    const create = (step, id, values) => write(step, id, (client) => client.createEntry(type, id, values));
    const update = (step, values) => write(step, alpha, (client, version) => (
      client.updateEntry(alpha, version, values)
    ));
    const publish = (step, id, offset = 0) => write(step, id, (client, version) => (
      client.publishEntry(id, version + offset)
    ));
    // A rejection must change neither the draft with its version nor the snapshot.
    async function readState(when) {
      await readDraft(`draft ${when}`, alpha);
      await read(`snapshot ${when}`, (client) => client.readEntry(alpha));
    }

    await create("create with an undeclared field", bravo, fields.undeclared);
    await readDraft("draft after the rejected creation", bravo);
    await create("create with values of the wrong type", charlie, fields.wrongTypes);
    await readDraft("draft after the second rejected creation", charlie);

    await create("create", alpha, fields.valid);
    await publish("publish", alpha);
    await readState("after the first publication");
    await update("update with an undeclared field", fields.undeclared);
    await readState("after an undeclared field");
    await update("update with values of the wrong type", fields.wrongTypes);
    await readState("after values of the wrong type");

    await update("update with values outside the limits", fields.outsideLimits);
    await publish("publish values outside the limits", alpha);
    await readState("after values outside the limits");
    await update("update without a required value", fields.withoutTitle);
    await publish("publish without a required value", alpha);
    await readState("after a missing required value");

    await update("correct the values", fields.corrected);
    await publish("publish with a stale version", alpha, -1);
    await readState("after a stale publication");
    await publish("publish the corrected values", alpha);
    await readState("after the corrected publication");
  },
};
