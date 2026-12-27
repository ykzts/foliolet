import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { createServer } from "node:http";
import { OperationalError } from "./clients.mjs";

const maxPayload = 1 << 20;
const probeTimeout = 15000;
const topicPattern = /^ContentManagement\.Entry\.([a-z_]{1,32})$/;

export const localTopics = ["create", "save", "publish", "unpublish", "delete"]
  .map((action) => `ContentManagement.Entry.${action}`);

/**
 * Receives the Webhooks of both services on a loopback port. The public URL has
 * to forward its requests to this port. Random paths separate the services and
 * keep out other requests. Only events for the entries of the run are kept.
 */
export async function startReceiver({ publicURL, port, entryIDs }) {
  const secret = randomBytes(16).toString("hex");
  const own = new Set(entryIDs);
  const deliveries = { local: new Map(), remote: new Map() };
  let probed = false;

  const server = createServer(async (request, response) => {
    const { pathname } = new URL(request.url, "http://127.0.0.1");
    const [, side] = /\/([a-z]+)$/.exec(pathname) ?? [];
    if (request.method !== "POST" || !pathname.endsWith(`/${secret}/${side}`)) {
      request.resume();
      response.writeHead(404).end();
      return;
    }
    let text = "";
    try {
      for await (const chunk of request.setEncoding("utf8")) {
        text += chunk;
        if (text.length > maxPayload) throw new Error("payload too large");
      }
    } catch {
      response.destroy();
      return;
    }
    if (side === "probe") probed = true;
    else if (deliveries[side]) record(deliveries[side], request.headers, text);
    response.writeHead(204).end();
  });

  function record(received, headers, text) {
    let body;
    try {
      body = JSON.parse(text);
    } catch {
      return;
    }
    if (!own.has(body?.sys?.id)) return;
    // A service can repeat a delivery, for example after a lost response.
    received.set(headers["x-contentful-idempotency-key"] ?? Symbol("no key"), {
      topic: headers["x-contentful-topic"],
      mediaType: headers["content-type"]?.split(";")[0].trim(),
      body,
    });
  }

  server.listen(port, "127.0.0.1");
  try {
    await once(server, "listening");
  } catch (error) {
    throw new OperationalError(`The Webhook receiver could not listen on port ${port} (${error.code}).`);
  }
  const base = publicURL.href.replace(/\/$/, "");

  return {
    secret,
    localURL: `http://127.0.0.1:${port}/${secret}/local`,
    remoteURL: `${base}/${secret}/remote`,

    /** Checks the public URL before the first remote write. */
    async probe(signal) {
      const timeout = AbortSignal.timeout(probeTimeout);
      await fetch(`${base}/${secret}/probe`, {
        method: "POST", redirect: "error", body: "{}",
        headers: { "Content-Type": "application/json" },
        signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
      }).then((response) => response.arrayBuffer()).catch(() => {});
      signal?.throwIfAborted();
      if (!probed) {
        throw new OperationalError(`The Webhook receiver URL did not forward a test request to port ${port}.`);
      }
    },

    count: () => deliveries.local.size + deliveries.remote.size,

    /** Pairs the events of both services by entry and topic, in order of the versions. */
    pair(ids) {
      const sides = Object.fromEntries(Object.entries(deliveries).map(([side, received]) => (
        [side, keyDeliveries([...received.values()], ids)]
      )));
      return [...new Set([...sides.local.keys(), ...sides.remote.keys()])].map((name) => ({
        name, local: describeDelivery(sides.local.get(name)), remote: describeDelivery(sides.remote.get(name)),
      }));
    },

    async close() {
      server.close();
      server.closeAllConnections();
    },
  };
}

function keyDeliveries(received, ids) {
  const keyed = new Map();
  const progress = ({ body: { sys } }) => sys.version ?? sys.revision ?? 0;
  received.sort((a, b) => progress(a) - progress(b));
  for (const [entryName, id] of Object.entries(ids)) {
    const counts = new Map();
    for (const delivery of received.filter(({ body }) => body.sys.id === id)) {
      const action = topicPattern.exec(delivery.topic)?.[1] ?? "other topic";
      const count = (counts.get(action) ?? 0) + 1;
      counts.set(action, count);
      keyed.set(`delivery, ${action} ${entryName}${count > 1 ? ` (${count})` : ""}`, delivery);
    }
  }
  return keyed;
}

function describeDelivery(delivery) {
  if (!delivery) return { status: "not delivered" };
  return { status: "delivered", mediaType: delivery.mediaType, body: delivery.body };
}
