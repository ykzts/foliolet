const entryNames = ["article", "location", "body"];

const publishedQueries = [
  ["punctuation boundary", "石畳"],
  ["Kyoto and cobblestones", "京都 石畳"],
  ["terms in separate Symbol fields", "日本 石畳"],
  ["terms in Symbol and Rich Text fields", "京都 小さな"],
  ["term inside a Rich Text phrase", "京都 トースト"],
  ["one-character query", "京"],
];

const richText = (value) => ({
  nodeType: "document", data: {}, content: [{
    nodeType: "paragraph", data: {}, content: [{ nodeType: "text", value, marks: [], data: {} }],
  }],
});

export const search = {
  name: "search",
  views: ["raw", "sdk"],
  entryNames,
  needsPreview: true,
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: true, required: false },
    { id: "location", name: "Location", type: "Symbol", localized: true, required: false },
    { id: "body", name: "Body", type: "RichText", localized: true, required: false },
  ],
  createFields({ defaultLocale, japaneseLocale }) {
    const title = (value) => ({ [defaultLocale]: "Synthetic article", [japaneseLocale]: value });
    const article = {
      title: title("朝の京都、石畳の道を歩く"),
      location: { [japaneseLocale]: "日本・京都" },
      body: { [japaneseLocale]: richText("帰りは大通りまで歩き、小さな喫茶店で厚切りのトーストを頼んだ。") },
    };
    return {
      article,
      // Each control has only one of the terms in 京都 小さな.
      location: { title: title("夕方の散歩"), location: article.location },
      body: {
        title: title("午後の散歩"), body: { [japaneseLocale]: richText("小さな焙煎所を訪ねる。") },
      },
      edited: { ...article, body: { [japaneseLocale]: richText("トーストを頼んだ。窓から庭が見えた。") } },
    };
  },
  async compare({ read, write, waitForIndexing }, { type, ids, fields, plan: { japaneseLocale } }) {
    for (const name of entryNames) {
      const id = ids[name];
      await write(`create ${name}`, id, (client) => client.createEntry(type, id, fields[name]));
      await write(`publish ${name}`, id, (client, version) => client.publishEntry(id, version));
    }

    async function readBoth(phase, cases) {
      await waitForIndexing();
      for (const api of ["delivery", "preview"]) {
        for (const [label, query] of cases) {
          await read(`${api}, ${phase}, ${label}${query ? ` (${query})` : ""}`, async (client) => {
            const { body, status, error } = await client.readEntries({
              content_type: type, locale: japaneseLocale, include: 0, order: "sys.id", ...(query && { query }),
            }, api);
            if (!body) return { status, error };
            return { status, error, body: {
              total: body.total, items: body.items?.map(({ sys }) => ({ sys: { id: sys?.id } })),
            } };
          });
        }
      }
    }

    await readBoth("published", [["fixture visibility"], ...publishedQueries]);
    await write("save an unpublished edit", ids.article, (client, version) => (
      client.updateEntry(ids.article, version, fields.edited)
    ));
    await readBoth("after an unpublished edit", [
      ["removed Rich Text term", "京都 小さな"], ["new Rich Text prefix", "京都 トースト"],
    ]);
  },
};
