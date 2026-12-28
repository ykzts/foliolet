import { once } from "node:events";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { startFoliolet } from "../harness.mjs";
import { localTopics } from "./receiver.mjs";

export const managementToken = "synthetic-management-token";
export const deliveryToken = "synthetic-delivery-token";
export const previewToken = "synthetic-preview-token";

const user = { sys: { type: "Link", linkType: "User", id: "synthetic-account" } };

/**
 * Stands in for Contentful in the offline tests. A second Foliolet process
 * stores the entries. This server adds locales, content type writes, tokens,
 * Webhook definitions, and the properties that only Contentful returns. The
 * change function edits a response, which makes the two services differ. The
 * relay function gets an event and the function that delivers it.
 */
export async function startFakeContentful(t, {
  space, environment, locales, contentTypes, environmentSys = {},
  seedLocales = locales, change = (_, response) => response,
  relay = (event, deliver) => deliver(event),
}) {
  const server = createServer();
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });
  const url = new URL(`http://127.0.0.1:${server.address().port}`);
  const relayPath = "/events";

  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-fake-"));
  t.after(() => rm(seedDirectory, { recursive: true, force: true }));
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space, environment, contentTypes,
    locales: seedLocales.map((locale) => ({
      code: locale.code, default: locale.default,
      ...(locale.fallbackCode && { fallback: locale.fallbackCode }), optional: locale.optional,
    })),
  }));
  const upstream = await startFoliolet(t, {
    seedDirectory, preview: true,
    webhooks: [{ name: "relay", url: new URL(relayPath, url).href, topics: localTopics }],
  });

  const prefix = `/spaces/${space}/environments/${environment}`;
  const state = {
    locales: locales.map((locale, i) => ({ sys: { type: "Locale", id: `existing-${i}` }, ...locale })),
    contentTypes: new Map(),
    webhooks: new Map(),
    writes: [],
  };

  async function handle(request) {
    const { method, path, token } = request;
    const management = token === managementToken;
    if (!management && token !== deliveryToken && token !== previewToken) return failure(401, "AccessTokenInvalid");
    if (management && method !== "GET") state.writes.push(`${method} ${path}`);
    if (path.startsWith(`/spaces/${space}/webhook_definitions/`)) return handleWebhook(request);
    if (path === prefix) return { status: 200, body: { sys: { type: "Environment", id: environment, ...environmentSys } } };
    if (path === `${prefix}/locales` && method === "GET") {
      return { status: 200, body: { sys: { type: "Array" }, items: state.locales } };
    }
    if (path === `${prefix}/locales`) {
      const locale = { ...request.body, sys: { type: "Locale", id: `created-${state.locales.length}` } };
      state.locales.push(locale);
      return { status: 201, body: locale };
    }
    if (path.startsWith(`${prefix}/locales/`)) {
      const count = state.locales.length;
      state.locales = state.locales.filter(({ sys }) => sys.id !== path.split("/").at(-1));
      return state.locales.length < count ? { status: 204 } : failure(404, "NotFound");
    }
    if (path.startsWith(`${prefix}/content_types/`)) return handleContentType(request);
    return forward(request, management, token === previewToken ? upstream.previewURL : upstream.baseURL);
  }

  function handleWebhook({ method, path, body }) {
    const id = path.split("/").at(-1);
    if (method === "PUT") {
      state.webhooks.set(id, body);
      return { status: 201, body: { sys: { type: "WebhookDefinition", id, version: 1 }, ...body } };
    }
    return state.webhooks.delete(id) ? { status: 204 } : failure(404, "NotFound");
  }

  /** Applies the filters of the definitions and sends an event to their URLs. */
  async function deliverEvent({ headers, body }) {
    const properties = { "sys.id": body.sys.id, "sys.environment.sys.id": body.sys.environment.sys.id };
    for (const { url: receiver, filters } of [...state.webhooks.values()]) {
      const matches = filters.every(({ equals, in: list }) => (equals
        ? properties[equals[0].doc] === equals[1]
        : list[1].includes(properties[list[0].doc])));
      if (!matches) continue;
      await fetch(receiver, { method: "POST", headers, body: JSON.stringify(body) }).then((r) => r.arrayBuffer());
    }
  }

  async function handleContentType({ method, path }) {
    const [id, published] = path.slice(`${prefix}/content_types/`.length).split("/");
    const current = state.contentTypes.get(id);
    if (!current && (method !== "PUT" || published)) return failure(404, "NotFound");
    if (method === "PUT") {
      state.contentTypes.set(id, published
        ? { version: current.version + 1, publishedVersion: current.version }
        : { version: 1 });
    } else if (method === "DELETE" && published) {
      const entries = await forward({ method: "GET", path: `${prefix}/entries`, search: `?content_type=${id}` }, true);
      if (entries.body.total) return failure(400, "BadRequest");
      state.contentTypes.set(id, { version: current.version + 1 });
    } else if (method === "DELETE") {
      if (current.publishedVersion) return failure(400, "BadRequest");
      state.contentTypes.delete(id);
      return { status: 204 };
    }
    return { status: 200, body: { sys: { type: "ContentType", id, ...state.contentTypes.get(id) } } };
  }

  async function forward({ method, path, search = "", headers = {}, text }, management, base = upstream.baseURL) {
    const forwarded = management
      ? { "Content-Type": "application/vnd.contentful.management.v1+json" }
      : { "Content-Type": "application/json" };
    for (const name of ["x-contentful-version", "x-contentful-content-type"]) {
      if (headers[name]) forwarded[name] = headers[name];
    }
    const response = await fetch(new URL(path + search, base), {
      method, headers: forwarded, body: text || undefined,
    });
    const received = await response.text();
    const body = received ? decorate(JSON.parse(received), management) : undefined;
    return { status: response.status, mediaType: response.headers.get("Content-Type"), body };
  }

  server.on("request", async (incoming, outgoing) => {
    let text = "";
    for await (const chunk of incoming) text += chunk;
    const { pathname: path, search } = new URL(incoming.url, "http://127.0.0.1");
    if (path === relayPath) {
      outgoing.writeHead(204).end();
      const headers = Object.fromEntries(
        ["content-type", "x-contentful-topic", "x-contentful-idempotency-key"]
          .map((name) => [name, incoming.headers[name]]),
      );
      // The receiver can already be closed during the cleanup.
      await Promise.resolve(relay({ headers, body: decorate(JSON.parse(text), true) }, deliverEvent)).catch(() => {});
      return;
    }
    const request = {
      method: incoming.method, path, search, headers: incoming.headers, text,
      body: text ? JSON.parse(text) : undefined,
      token: incoming.headers.authorization?.replace("Bearer ", ""),
    };
    try {
      const { status, mediaType, body } = await change(request, await handle(request));
      outgoing.writeHead(status, { "Content-Type": mediaType ?? "application/json" });
      outgoing.end(body && JSON.stringify(body));
    } catch {
      outgoing.destroy();
    }
  });
  return {
    endpoints: { managementURL: url, deliveryURL: url, previewURL: url, graphqlURL: url },
    state,
    listEntries: async () => (await forward({ method: "GET", path: `${prefix}/entries` }, true)).body.items,
    listAssets: async () => (await forward({ method: "GET", path: `${prefix}/assets` }, true)).body.items,
  };
}

function failure(status, id) {
  return { status, body: { sys: { type: "Error", id }, message: "Synthetic message", requestId: "synthetic-request" } };
}

function decorate(body, management) {
  if (!body.sys) return body;
  if (body.sys.type === "Array") {
    return { ...body, items: body.items.map((item) => decorate(item, management)) };
  }
  if (body.sys.type === "Error") {
    return { ...body, message: "Synthetic message", requestId: "synthetic-request" };
  }
  return {
    ...body,
    metadata: { tags: [], concepts: [] },
    sys: { ...body.sys, ...(management && { createdBy: user, updatedBy: user, automationTags: [] }) },
  };
}
