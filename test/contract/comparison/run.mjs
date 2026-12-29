import { randomBytes } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";
import { startFoliolet } from "../harness.mjs";
import { OperationalError } from "./clients.mjs";
import { formatDifferences } from "./comparator.mjs";
import { assetURLVariables, prepareAssetURLFixtures, readAssetURLs } from "./groups/asset-urls.mjs";
import { cleanUp, inspectEnvironment, provision } from "./environment.mjs";
import { localTopics, startReceiver } from "./receiver.mjs";
import { groups, planResources, runScenarios } from "./scenarios.mjs";

export const managementVariable = "FOLIOLET_COMPARE_MANAGEMENT_TOKEN";
export const deliveryVariable = "FOLIOLET_COMPARE_DELIVERY_TOKEN";
export const previewVariable = "FOLIOLET_COMPARE_PREVIEW_TOKEN";
export const webhookURLVariable = "FOLIOLET_COMPARE_WEBHOOK_URL";
export const webhookPortVariable = "FOLIOLET_COMPARE_WEBHOOK_PORT";
const previewGroups = [...groups.values()].filter(({ needsPreview }) => needsPreview).map(({ name }) => name);
/** Variables that the local Foliolet process must not inherit. */
export const privateVariables = [
  managementVariable, deliveryVariable, previewVariable, webhookURLVariable, webhookPortVariable,
  ...Object.values(assetURLVariables),
];
export const usage = `Usage: npm run compare -- --allow-remote-writes=<space ID>/<environment ID>
         [--scenarios=<group>[,<group>...]]

Compares Foliolet with a disposable Contentful environment. The option names the
environment and permits the comparison to create, publish, and delete synthetic
resources in it. Set ${managementVariable},
${deliveryVariable}, and FOLIOLET_BIN.

Scenario groups: ${[...groups.keys()].join(", ")}. The default is entries.
These groups need ${previewVariable}: ${previewGroups.join(", ")}.
The webhooks
group needs ${webhookURLVariable}, a public URL that forwards to
the loopback port in ${webhookPortVariable}. The asset-urls group
needs the image fixtures described in the contract README.`;

const contentful = {
  managementURL: new URL("https://api.contentful.com"),
  deliveryURL: new URL("https://cdn.contentful.com"),
  previewURL: new URL("https://preview.contentful.com"),
  graphqlURL: new URL("https://graphql.contentful.com"),
};
// Milliseconds. Contentful documents no upper bound for the delay of its read APIs or of Webhooks.
const defaultTiming = { settleAfterWrite: 60000, settle: 5000, interval: 1000, pause: 1000 };
const scopePattern = /^([\w-][\w.-]{0,63})\/([\w-][\w.-]{0,63})$/;

/**
 * Runs the comparison and returns the exit code: 0 for equal behavior, 1 for
 * mismatches, and 2 if the comparison or its cleanup could not be completed.
 */
export async function main({
  args, env, print, signal, endpoints = contentful, timing = defaultTiming,
  run = createRunID(),
}) {
  const assetSecrets = Object.values(assetURLVariables).map((name) => env[name]).filter(Boolean)
    .map((url) => url.replace(/^https:/, ""));
  const secrets = [
    ...[managementVariable, deliveryVariable, previewVariable, webhookURLVariable].map((name) => env[name]).filter(Boolean),
    ...assetSecrets.flatMap((url) => [`https:${url}`, url]),
  ];
  const log = (text) => print(secrets.reduce((line, secret) => line.replaceAll(secret, "<redacted>"), text));
  try {
    const options = parseOptions(args);
    if (options.help) {
      log(usage);
      return 0;
    }
    const remote = {
      name: "Contentful", ...endpoints, ...options.scope, ...readTokens(env, options.scenarios),
    };
    const receiver = options.scenarios.includes("webhooks") ? readReceiver(env) : undefined;
    const assetURLFixtures = options.scenarios.includes("asset-urls") ? readAssetURLs(env, remote.space) : undefined;
    return await compare({ remote, scenarios: options.scenarios, receiver, assetURLFixtures, run, timing, signal, log });
  } catch (error) {
    log(explain(error, signal));
    return 2;
  }
}

/**
 * Uses letters only. GraphQL derives type names from content type IDs, and
 * digits would make the boundaries between words ambiguous.
 */
function createRunID() {
  const letters = Array.from(randomBytes(8).toString("hex"), (digit) => (
    String.fromCharCode("a".charCodeAt(0) + Number.parseInt(digit, 16))
  ));
  return `foliolet-compare-${letters.join("")}`;
}

function parseOptions(args) {
  let values;
  try {
    ({ values } = parseArgs({
      args, options: {
        "allow-remote-writes": { type: "string" },
        scenarios: { type: "string", default: "entries" },
        help: { type: "boolean" },
      },
    }));
  } catch {
    throw new OperationalError(`Unknown or incomplete option.\n\n${usage}`);
  }
  if (values.help) return { help: true };
  const match = scopePattern.exec(values["allow-remote-writes"] ?? "");
  if (!match) {
    throw new OperationalError(`Remote writes need explicit permission for one environment.\n\n${usage}`);
  }
  const scenarios = [...new Set(values.scenarios.split(","))];
  if (!scenarios.every((name) => groups.has(name))) {
    throw new OperationalError(`Unknown scenario group.\n\n${usage}`);
  }
  return { scope: { space: match[1], environment: match[2] }, scenarios };
}

function requireVariables(env, names) {
  for (const name of names) {
    if (!env[name]) throw new OperationalError(`Set ${name}.`);
  }
}

function readTokens(env, scenarios) {
  const preview = scenarios.some((name) => groups.get(name).needsPreview);
  requireVariables(env, [
    managementVariable, deliveryVariable, "FOLIOLET_BIN", ...(preview ? [previewVariable] : []),
  ]);
  return {
    managementToken: env[managementVariable], deliveryToken: env[deliveryVariable],
    ...(preview && { previewToken: env[previewVariable] }),
  };
}

function readReceiver(env) {
  requireVariables(env, [webhookURLVariable, webhookPortVariable]);
  const publicURL = URL.parse(env[webhookURLVariable]);
  if (!publicURL || !["http:", "https:"].includes(publicURL.protocol) ||
    publicURL.username || publicURL.password || publicURL.search || publicURL.hash) {
    throw new OperationalError(
      `${webhookURLVariable} must be an HTTP URL without credentials, a query, or a fragment.`,
    );
  }
  const port = Number(env[webhookPortVariable]);
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    throw new OperationalError(`${webhookPortVariable} must be a port number.`);
  }
  return { publicURL, port };
}

async function compare({ remote, scenarios, receiver: receiverOptions, assetURLFixtures, run, timing, signal, log }) {
  const plan = await inspectEnvironment(remote, timing, {
    japanese: scenarios.includes("search"), fallback: scenarios.some((name) => name !== "search"),
  });
  const assets = assetURLFixtures
    ? await prepareAssetURLFixtures(remote, plan.defaultLocale, assetURLFixtures, timing)
    : [];
  plan.assetURLFixtures = assetURLFixtures;
  const resources = planResources(run, plan, scenarios);
  signal?.throwIfAborted();
  const cleanups = [];
  let mismatches = 0;
  let remaining = [];
  try {
    // A local problem must surface before the first remote write.
    let receiver;
    if (receiverOptions) {
      const entryIDs = resources.plans.filter(({ group }) => group.name === "webhooks")
        .flatMap(({ ids }) => Object.values(ids));
      receiver = await startReceiver({ ...receiverOptions, entryIDs });
      cleanups.push(receiver.close);
      await receiver.probe(signal);
      resources.webhook = describeWebhook(run, remote, receiver.remoteURL, entryIDs);
    }
    const local = await startLocal(cleanups, remote, plan, resources.contentTypes, assets, receiver);
    log(`Run ${run}`);
    try {
      await provision(remote, run, plan, resources, { timing, signal });
      const checks = { raw: 0, sdk: 0, webhook: 0 };
      await runScenarios({
        local, remote, plans: resources.plans, plan, receiver, timing, signal,
        onResult(result) {
          checks[result.view]++;
          if (result.differences.length) {
            mismatches++;
            log(formatDifferences(result));
          }
        },
      });
      const counts = receiver
        ? `${checks.raw} raw responses, ${checks.sdk} SDK results, and ${checks.webhook} Webhook deliveries`
        : `${checks.raw} raw responses and ${checks.sdk} SDK results`;
      log(`Compared ${counts}: ${mismatches} mismatches`);
    } finally {
      remaining = await cleanUp(remote, run, plan, resources, timing);
      for (const name of remaining) log(`Could not delete ${name}. Delete it by hand.`);
    }
  } finally {
    for (const cleanup of cleanups.reverse()) await cleanup();
  }
  if (remaining.length) return 2;
  return mismatches ? 1 : 0;
}

/** Contentful sends only the events of the synthetic entries to the receiver. */
function describeWebhook(run, { environment }, url, entryIDs) {
  return {
    id: run,
    name: `Foliolet comparison ${run}`,
    url,
    topics: ["Entry.*"],
    filters: [
      { equals: [{ doc: "sys.environment.sys.id" }, environment] },
      { in: [{ doc: "sys.id" }, entryIDs] },
    ],
  };
}

/** Starts Foliolet with the locales and content types of the remote environment. */
async function startLocal(cleanups, remote, plan, contentTypes, assets, receiver) {
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-compare-"));
  cleanups.push(() => rm(seedDirectory, { recursive: true, force: true }));
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space: remote.space, environment: remote.environment,
    locales: plan.locales, contentTypes, assets,
  }));
  const lifecycle = { after: (stop) => cleanups.push(stop) };
  const { baseURL, previewURL } = await startFoliolet(lifecycle, {
    seedDirectory, preview: Boolean(remote.previewToken),
    ...(receiver && {
      webhooks: [{ name: "comparison", url: receiver.localURL, topics: localTopics }],
    }),
  }).catch((error) => {
    throw new OperationalError(`Foliolet did not start: ${error.message}`);
  });
  return {
    name: "Foliolet", space: remote.space, environment: remote.environment,
    managementURL: baseURL, deliveryURL: baseURL, graphqlURL: baseURL,
    managementToken: "offline-management-token", deliveryToken: "offline-delivery-token",
    ...(previewURL && { previewURL, previewToken: "offline-preview-token" }),
  };
}

/** Messages of other errors can contain requests, so only their origin is shown. */
function explain(error, signal) {
  if (signal?.aborted) return "The comparison was interrupted.";
  if (error instanceof OperationalError) return error.message;
  const frames = String(error?.stack).split("\n").filter((line) => /^\s+at /.test(line));
  return [`The comparison failed unexpectedly (${error?.name}).`, ...frames].join("\n");
}
