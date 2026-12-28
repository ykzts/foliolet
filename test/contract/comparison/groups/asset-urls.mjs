import { OperationalError, callRemote, sendRaw } from "../clients.mjs";

export const assetURLVariables = {
  published: "FOLIOLET_COMPARE_PUBLISHED_ASSET_URL",
  draft: "FOLIOLET_COMPARE_DRAFT_ASSET_URL",
  foreign: "FOLIOLET_COMPARE_FOREIGN_ASSET_URL",
};

export function readAssetURLs(env, space) {
  return Object.fromEntries(Object.entries(assetURLVariables).map(([name, variable]) => {
    const match = /^(?:https:)?\/\/(images\.ctfassets\.net\/([\w-]+)\/([\w-]{1,64})\/[\w-]+\/[^\s()[\]<>?#]+)$/.exec(env[variable] ?? "");
    if (!match || (match[2] === space) !== (name !== "foreign")) {
      const scope = name === "foreign" ? "a different space" : "the comparison space";
      throw new OperationalError(`Set ${variable} to an original Contentful image URL from ${scope}.`);
    }
    return [name, { url: `//${match[1]}`, space: match[2], id: match[3] }];
  }));
}

/** Verifies publication state and builds equivalent local asset metadata. */
export async function prepareAssetURLFixtures(target, locale, fixtures, timing) {
  const read = (api, id, query) => callRemote(
    () => sendRaw(target, api, `/assets/${id}`, { query }), { read: true, pause: timing.pause },
  );
  if (fixtures.published.id === fixtures.draft.id) {
    throw new OperationalError("The published and draft image fixtures must be distinct.");
  }
  const assets = [];
  for (const name of ["published", "draft"]) {
    const { id, url } = fixtures[name];
    const published = name === "published";
    const delivery = await read("delivery", id, { locale });
    const management = await read("management", id);
    const file = management.body?.fields?.file?.[locale];
    const sameURL = (value) => typeof value === "string" && value.replace(/^https:/, "") === url;
    if (management.status !== 200 || !sameURL(file?.url) ||
      (published && (delivery.status !== 200 || !sameURL(delivery.body?.fields?.file?.url))) ||
      (!published && (delivery.status !== 404 || management.body?.sys?.publishedVersion))) {
      throw new OperationalError(`The ${name} image fixture does not match its URL or publication state.`);
    }
    assets.push({
      id, status: published ? "published" : "draft",
      fields: {
        title: { [locale]: `${name} image` },
        file: { [locale]: { url, contentType: file.contentType, fileName: file.fileName } },
      },
    });
  }
  return assets;
}

const forms = {
  image: (url) => `![Card](${url})`,
  link: (url) => `[Card](${url})`,
  bare: (url) => url,
};

const cases = [{ name: "alpha", label: "explicit Asset link" }];
for (const field of ["text", "symbol"]) {
  for (const [format, wrap] of Object.entries(forms)) {
    for (const [scheme, prefix] of [["scheme-relative", ""], ["https", "https:"]]) {
      cases.push({
        name: `${field[0]}-${format[0]}-${prefix ? "https" : "relative"}`, label: `${field} ${format}, ${scheme}`,
        field, fixture: "published", value: (url) => wrap(prefix + url),
      });
    }
  }
  for (const [fixture, label, suffix] of [
    ["published", "Images API parameters", "?w=80&fm=webp"],
    ["draft", "unpublished image", ""],
    ["foreign", "image from another space", ""],
  ]) {
    cases.push({
      name: `${field[0]}-${fixture}`, label: `${field} image, ${label}`,
      field, fixture, value: (url) => forms.image(url + suffix),
    });
  }
}

export const assetURLs = {
  name: "asset-urls",
  views: ["raw", "sdk"],
  entryNames: cases.map(({ name }) => name),
  contentTypeFields: () => [
    { id: "title", name: "Title", type: "Symbol", localized: false, required: false },
    { id: "text", name: "Text", type: "Text", localized: false, required: false },
    { id: "symbol", name: "Symbol", type: "Symbol", localized: false, required: false },
    { id: "image", name: "Image", type: "Link", linkType: "Asset", localized: false, required: false },
  ],
  createFields({ defaultLocale: locale, assetURLFixtures }) {
    const link = { sys: { type: "Link", linkType: "Asset", id: assetURLFixtures.published.id } };
    return Object.fromEntries(cases.map(({ name, field, fixture, value }) => [
      name,
      {
        title: { [locale]: name },
        ...(field ? { [field]: { [locale]: value(assetURLFixtures[fixture].url) } } : { image: { [locale]: link } }),
      },
    ]));
  },
  async compare({ read, write }, { type, ids, fields, plan: { assetURLFixtures } }) {
    for (const { name } of cases) {
      const id = ids[name];
      await write(`create ${name}`, id, (client) => client.createEntry(type, id, fields[name]));
      await write(`publish ${name}`, id, (client, version) => client.publishEntry(id, version));
    }

    // Compare identity and count only. Fixture URLs and asset fields stay private.
    for (const { name, label, fixture = "published" } of cases) {
      const { id: assetID, space } = assetURLFixtures[fixture];
      for (const include of [1, 2, 0]) {
        await read(`${label}, include=${include}`, async (client) => {
          const { body, ...outcome } = await client.readEntriesUnresolved({
            content_type: type, "sys.id": ids[name], include,
          });
          if (!body) return outcome;
          const assets = body.includes?.Asset ?? [];
          return {
            ...outcome,
            body: {
              entryVisible: body.items?.some(({ sys }) => sys?.id === ids[name]) ?? false,
              referencedAssetIncluded: assets.some(({ sys }) => sys?.id === assetID && sys?.space?.sys?.id === space),
              assetCount: assets.length,
            },
          };
        });
      }
    }
  },
};
