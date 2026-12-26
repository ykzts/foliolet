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
 * so only their code is kept.
 */
export async function sendRaw(target, api, path, { method = "GET", query, headers, body } = {}) {
  const management = api === "management";
  const url = new URL(
    `/spaces/${target.space}/environments/${target.environment}${path}`,
    management ? target.managementURL : target.deliveryURL,
  );
  url.search = new URLSearchParams(query);
  let response;
  let text;
  try {
    response = await fetch(url, {
      method,
      redirect: "error",
      signal: AbortSignal.timeout(requestTimeout),
      headers: {
        Authorization: `Bearer ${management ? target.managementToken : target.deliveryToken}`,
        ...(management && { Accept: managementType, "Content-Type": managementType }),
        ...headers,
      },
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
  if (response.ok) {
    return { status: response.status, mediaType: text ? mediaType : undefined, body: payload };
  }
  return { status: response.status, mediaType, error: payload?.sys?.id };
}

function transportError(target, error) {
  const code = [error.cause?.code, error.code, error.name].find((value) => /^\w+$/.test(value ?? ""));
  return new OperationalError(`A request to ${target.name} failed (${code ?? "unknown error"}).`);
}

/** The scenario operations as raw HTTP requests. */
export function createRawClient(target) {
  const manage = (path, options) => sendRaw(target, "management", path, options);
  return {
    readEntries: (query) => sendRaw(target, "delivery", "/entries", { query }),
    readEntry: (id, query) => sendRaw(target, "delivery", `/entries/${id}`, { query }),
    createEntry: (contentType, id, fields) => manage(`/entries/${id}`, {
      method: "PUT", headers: { "X-Contentful-Content-Type": contentType }, body: { fields },
    }),
    readDraft: (id) => manage(`/entries/${id}`),
    updateEntry: (id, version, fields) => manage(`/entries/${id}`, {
      method: "PUT", headers: { "X-Contentful-Version": String(version) }, body: { fields },
    }),
    publishEntry: (id, version) => manage(`/entries/${id}/published`, {
      method: "PUT", headers: { "X-Contentful-Version": String(version) },
    }),
    unpublishEntry: (id) => manage(`/entries/${id}/published`, { method: "DELETE" }),
    deleteEntry: (id) => manage(`/entries/${id}`, { method: "DELETE" }),
  };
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
  const delivery = createDeliveryClient({
    ...connection(target.deliveryURL),
    space: target.space, environment: target.environment, accessToken: target.deliveryToken,
  });
  const { entry } = createManagementClient({
    ...connection(target.managementURL), accessToken: target.managementToken,
  }, {
    type: "plain", defaults: { spaceId: target.space, environmentId: target.environment },
  });

  async function project(operation) {
    try {
      const value = await operation();
      return { status: "resolved", body: value ? JSON.parse(JSON.stringify(value)) : null };
    } catch (error) {
      // getEntry reports a missing entry itself, because it reads a collection.
      if (error.sys?.type === "Error") return { status: "rejected", error: error.sys.id };
      let details;
      try {
        details = JSON.parse(error.message);
      } catch {
        throw transportError(target, error);
      }
      return { status: details.status ?? "rejected", error: error.name };
    }
  }
  // The SDK selects all locales with a modifier instead of a query option.
  const read = ({ locale, ...query } = {}) => (locale === "*"
    ? [delivery.withAllLocales, query]
    : [delivery, { ...query, ...(locale && { locale }) }]);
  return {
    readEntries: (options) => project(() => {
      const [client, query] = read(options);
      return client.getEntries(query);
    }),
    readEntry: (id, options) => project(() => {
      const [client, query] = read(options);
      return client.getEntry(id, query);
    }),
    createEntry: (contentTypeId, entryId, fields) => project(() => (
      entry.createWithId({ contentTypeId, entryId }, { fields })
    )),
    readDraft: (entryId) => project(() => entry.get({ entryId })),
    updateEntry: (entryId, version, fields) => project(() => (
      entry.update({ entryId }, { sys: { version }, fields })
    )),
    publishEntry: (entryId, version) => project(() => (
      entry.publish({ entryId }, { sys: { version }, fields: {} })
    )),
    unpublishEntry: (entryId) => project(() => entry.unpublish({ entryId })),
    deleteEntry: async (entryId) => {
      const outcome = await project(() => entry.delete({ entryId }));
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
