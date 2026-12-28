import { setTimeout as delay } from "node:timers/promises";
import { createClient as createDeliveryClient } from "contentful";
import { createClient as createManagementClient } from "contentful-management";

const managementType = "application/vnd.contentful.management.v1+json";
const requestTimeout = 15000;
const maxAttempts = 6;

/** A failure of the comparison itself. Its message is safe to print. */
export class OperationalError extends Error {
  name = "OperationalError";
}

/**
 * Sends a request and returns an outcome. Transport errors can quote headers,
 * so only their code is kept. The path is relative to the environment, or to
 * the space with spaceLevel.
 */
export async function sendRaw(target, api, path, { query, headers, spaceLevel, ...options } = {}) {
  const management = api === "management";
  const environment = spaceLevel ? "" : `/environments/${target.environment}`;
  const url = new URL(`/spaces/${target.space}${environment}${path}`, target[`${api}URL`]);
  url.search = new URLSearchParams(query);
  const { ok, payload, ...outcome } = await send(target, url, {
    ...options,
    headers: {
      Authorization: `Bearer ${target[`${api}Token`]}`,
      ...(management && { Accept: managementType, "Content-Type": managementType }),
      ...headers,
    },
  });
  if (ok) return { ...outcome, body: payload };
  return { ...outcome, error: payload?.sys?.id, ...(management && describeProblems(payload)) };
}

/** Queries GraphQL. Data and errors can occur together, so an outcome keeps both. */
export async function sendGraphQL(target, query, variables) {
  const url = new URL(
    `/content/v1/spaces/${target.space}/environments/${target.environment}`, target.graphqlURL,
  );
  const { ok, payload, ...outcome } = await send(target, url, {
    method: "POST",
    headers: { Authorization: `Bearer ${target.deliveryToken}`, "Content-Type": "application/json" },
    body: { query, variables },
  });
  const { errors, ...body } = payload ?? {};
  return { ...outcome, body, errors: Array.isArray(errors) ? errors : [] };
}

/** Rejected drafts and publications list every problem. */
function describeProblems(payload) {
  const problems = payload?.details?.errors;
  return Array.isArray(problems) ? { problems } : {};
}

async function send(target, url, { method = "GET", headers, body }) {
  let response;
  let text;
  try {
    response = await fetch(url, {
      method,
      redirect: "error",
      signal: AbortSignal.timeout(requestTimeout),
      headers,
      body: body && JSON.stringify(body),
    });
    text = await response.text();
  } catch (error) {
    throw transportError(target, error);
  }
  let payload = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = { nonJSON: true };
    }
  }
  const mediaType = response.headers.get("Content-Type")?.split(";")[0].trim();
  return {
    ok: response.ok, status: response.status, payload,
    mediaType: text || !response.ok ? mediaType : undefined,
  };
}

function transportError(target, error) {
  const code = [error.cause?.code, error.code, error.name].find((value) => /^\w+$/.test(value ?? ""));
  return new OperationalError(`A request to ${target.name} failed (${code ?? "unknown error"}).`);
}

const versionHeaders = (version) => (
  version === undefined ? {} : { "X-Contentful-Version": String(version) }
);

/** The scenario operations as raw HTTP requests. An undefined version sends no header. */
export function createRawClient(target) {
  const manage = (path, options) => sendRaw(target, "management", path, options);
  return {
    readEntries: (query, api = "delivery") => sendRaw(target, api, "/entries", { query }),
    readEntriesUnresolved: (query) => sendRaw(target, "delivery", "/entries", { query }),
    readEntry: (id, query, api = "delivery") => sendRaw(target, api, `/entries/${id}`, { query }),
    sync: (query) => syncRaw(target, query),
    queryGraphQL: (query, variables) => sendGraphQL(target, query, variables),
    createEntry: (contentType, id, fields) => manage(`/entries/${id}`, {
      method: "PUT", headers: { "X-Contentful-Content-Type": contentType }, body: { fields },
    }),
    readDraft: (id) => manage(`/entries/${id}`),
    updateEntry: (id, version, fields) => manage(`/entries/${id}`, {
      method: "PUT", headers: versionHeaders(version), body: { fields },
    }),
    publishEntry: (id, version) => manage(`/entries/${id}/published`, {
      method: "PUT", headers: versionHeaders(version),
    }),
    unpublishEntry: (id) => manage(`/entries/${id}/published`, { method: "DELETE" }),
    deleteEntry: (id) => manage(`/entries/${id}`, { method: "DELETE" }),
    createAsset: (id, fields) => manage(`/assets/${id}`, { method: "PUT", body: { fields } }),
  };
}

/**
 * Follows the pages of a synchronization. Only the token of a link is used, so
 * credentials are never sent to a host that a response names.
 */
async function syncRaw(target, { token, ...options }) {
  const items = [];
  const pageSizes = [];
  for (let query = token ? { sync_token: token } : options; ;) {
    const { body, ...outcome } = await sendRaw(target, "delivery", "/sync", { query });
    if (outcome.error || !Array.isArray(body?.items)) return { ...outcome, body };
    items.push(...body.items);
    pageSizes.push(body.items.length);
    const link = body.nextPageUrl ?? body.nextSyncUrl;
    const next = URL.canParse(link) && new URL(link).searchParams.get("sync_token");
    if (!next) throw new OperationalError(`${target.name} returned a sync page without a token.`);
    if (!body.nextPageUrl) return { ...outcome, body: { items, pageSizes }, token: next };
    query = { sync_token: next };
  }
}

/** The same operations through the pinned SDKs, projected to plain JSON. */
export function createSDKClient(target) {
  const connection = (url) => ({
    host: url.host,
    insecure: url.protocol === "http:",
    ...(url.protocol === "http:" && { proxy: false }),
    timeout: requestTimeout,
    retryOnError: false,
    // The default handler writes request details to the console.
    logHandler: () => {},
  });
  const createReader = (api) => createDeliveryClient({
    ...connection(target[`${api}URL`]),
    space: target.space, environment: target.environment, accessToken: target[`${api}Token`],
  });
  const readers = {
    delivery: createReader("delivery"),
    ...(target.previewToken && { preview: createReader("preview") }),
  };
  const { asset, entry } = createManagementClient({
    ...connection(target.managementURL), accessToken: target.managementToken,
  }, {
    type: "plain", defaults: { spaceId: target.space, environmentId: target.environment },
  });

  async function project(operation, describeFailure = () => ({})) {
    try {
      const value = await operation();
      return { status: "resolved", body: value ? JSON.parse(JSON.stringify(value)) : null };
    } catch (error) {
      // getEntry reports a missing entry itself, because it reads a collection.
      if (error.sys?.type === "Error") return { status: "rejected", error: error.sys.id };
      // The SDK passes on the errors of a synchronization without converting them.
      if (error.response) {
        return { status: error.response.status, error: error.response.data?.sys?.id };
      }
      let details;
      try {
        details = JSON.parse(error.message);
      } catch {
        throw transportError(target, error);
      }
      return { status: details.status ?? "rejected", error: error.name, ...describeFailure(details) };
    }
  }
  const manage = (operation) => project(operation, describeProblems);
  // The SDK selects all locales with a modifier instead of a query option.
  const read = ({ locale, ...query } = {}, api = "delivery") => (locale === "*"
    ? [readers[api].withAllLocales, query]
    : [readers[api], { ...query, ...(locale && { locale }) }]);
  return {
    readEntries: (options, api) => project(() => {
      const [client, query] = read(options, api);
      return client.getEntries(query);
    }),
    readEntriesUnresolved: (query) => project(() => readers.delivery.withoutLinkResolution.getEntries(query)),
    readEntry: (id, options, api) => project(() => {
      const [client, query] = read(options, api);
      return client.getEntry(id, query);
    }),
    sync: async ({ token, ...options }) => {
      // Unrelated content can have cyclic links, which cannot become plain JSON.
      const client = readers.delivery.withoutLinkResolution;
      const { body, ...outcome } = await project(() => (
        client.sync(token ? { nextSyncToken: token } : options)
      ));
      if (!body) return outcome;
      const { nextSyncToken, entries, assets, deletedEntries, deletedAssets } = body;
      return {
        ...outcome, body: { items: [...entries, ...assets, ...deletedEntries, ...deletedAssets] },
        token: nextSyncToken,
      };
    },
    createEntry: (contentTypeId, entryId, fields) => manage(() => (
      entry.createWithId({ contentTypeId, entryId }, { fields })
    )),
    createAsset: (assetId, fields) => manage(() => asset.createWithId({ assetId }, { fields })),
    readDraft: (entryId) => manage(() => entry.get({ entryId })),
    updateEntry: (entryId, version, fields) => manage(() => (
      entry.update({ entryId }, { sys: { version }, fields })
    )),
    publishEntry: (entryId, version) => manage(() => (
      entry.publish({ entryId }, { sys: { version }, fields: {} })
    )),
    unpublishEntry: (entryId) => manage(() => entry.unpublish({ entryId })),
    deleteEntry: async (entryId) => {
      const outcome = await manage(() => entry.delete({ entryId }));
      // What the SDK resolves to after a deletion is not part of the API.
      return outcome.error ? outcome : { status: outcome.status, body: null };
    },
  };
}

/**
 * Runs an operation against Contentful. Waits out rate limits, repeats reads
 * after server and connection errors, and stops if the comparison cannot continue.
 */
export async function callRemote(operation, { read = false, pause }) {
  for (let attempt = 1; ; attempt++) {
    let outcome;
    try {
      outcome = await operation();
    } catch (error) {
      if (!read || attempt === maxAttempts || !(error instanceof OperationalError)) throw error;
      await delay(pause * 2 ** (attempt - 1));
      continue;
    }
    const { status } = outcome;
    if (status === 401 || status === 403) {
      throw new OperationalError(`Contentful denied access to an operation (${status}).`);
    }
    if (status !== 429 && !(status >= 500)) return outcome;
    if (attempt === maxAttempts || (status !== 429 && !read)) {
      throw new OperationalError(`Contentful could not complete a request (${status}).`);
    }
    await delay(pause * 2 ** (attempt - 1));
  }
}
