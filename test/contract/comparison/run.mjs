import { randomBytes } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";
import { startFoliolet } from "../harness.mjs";
import { OperationalError } from "./clients.mjs";
import { formatDifferences } from "./comparator.mjs";
import { cleanUp, inspectEnvironment, provision } from "./environment.mjs";
import { planResources, runScenarios } from "./scenarios.mjs";

export const managementVariable = "FOLIOLET_COMPARE_MANAGEMENT_TOKEN";
export const deliveryVariable = "FOLIOLET_COMPARE_DELIVERY_TOKEN";
export const usage = `Usage: npm run compare -- --allow-remote-writes=<space ID>/<environment ID>

Compares Foliolet with a disposable Contentful environment. The option names the
environment and permits the comparison to create, publish, and delete synthetic
resources in it. Set ${managementVariable},
${deliveryVariable}, and FOLIOLET_BIN.`;

const contentful = {
  managementURL: new URL("https://api.contentful.com"),
  deliveryURL: new URL("https://cdn.contentful.com"),
};
// Milliseconds. Contentful documents no upper bound for the delay of the CDA.
const defaultTiming = { settleAfterWrite: 60000, settle: 5000, interval: 1000, pause: 1000 };
const scopePattern = /^([\w-][\w.-]{0,63})\/([\w-][\w.-]{0,63})$/;

/**
 * Runs the comparison and returns the exit code: 0 for equal behavior, 1 for
 * mismatches, and 2 if the comparison or its cleanup could not be completed.
 */
export async function main({
  args, env, print, signal, endpoints = contentful, timing = defaultTiming,
  run = `foliolet-compare-${randomBytes(8).toString("hex")}`,
}) {
  const secrets = [env[managementVariable], env[deliveryVariable]].filter(Boolean);
  const log = (text) => print(secrets.reduce((line, secret) => line.replaceAll(secret, "<redacted>"), text));
  try {
    const options = parseOptions(args);
    if (options.help) {
      log(usage);
      return 0;
    }
    const remote = { name: "Contentful", ...endpoints, ...options.scope, ...readTokens(env) };
    return await compare({ remote, run, timing, signal, log });
  } catch (error) {
    log(explain(error, signal));
    return 2;
  }
}

function parseOptions(args) {
  let values;
  try {
    ({ values } = parseArgs({
      args, options: { "allow-remote-writes": { type: "string" }, help: { type: "boolean" } },
    }));
  } catch {
    throw new OperationalError(`Unknown or incomplete option.\n\n${usage}`);
  }
  if (values.help) return { help: true };
  const match = scopePattern.exec(values["allow-remote-writes"] ?? "");
  if (!match) {
    throw new OperationalError(`Remote writes need explicit permission for one environment.\n\n${usage}`);
  }
  return { scope: { space: match[1], environment: match[2] } };
}

function readTokens(env) {
  for (const name of [managementVariable, deliveryVariable, "FOLIOLET_BIN"]) {
    if (!env[name]) throw new OperationalError(`Set ${name}.`);
  }
  return { managementToken: env[managementVariable], deliveryToken: env[deliveryVariable] };
}

async function compare({ remote, run, timing, signal, log }) {
  const resources = planResources(run);
  const plan = await inspectEnvironment(remote, timing);
  signal?.throwIfAborted();
  const cleanups = [];
  let mismatches = 0;
  let remaining = [];
  try {
    // A local problem must surface before the first remote write.
    const local = await startLocal(cleanups, remote, plan, resources.contentTypes);
    log(`Run ${run}`);
    try {
      await provision(remote, run, plan, resources.contentTypes, { timing, signal });
      const checks = { raw: 0, sdk: 0 };
      await runScenarios({
        local, remote, plans: resources.plans, plan, timing, signal,
        onResult(result) {
          checks[result.view]++;
          if (result.differences.length) {
            mismatches++;
            log(formatDifferences(result));
          }
        },
      });
      log(`Compared ${checks.raw} raw responses and ${checks.sdk} SDK results: ${mismatches} mismatches`);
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

/** Starts Foliolet with the locales and content types of the remote environment. */
async function startLocal(cleanups, remote, plan, contentTypes) {
  const seedDirectory = await mkdtemp(join(tmpdir(), "foliolet-compare-"));
  cleanups.push(() => rm(seedDirectory, { recursive: true, force: true }));
  await writeFile(join(seedDirectory, "seed.json"), JSON.stringify({
    version: 1, space: remote.space, environment: remote.environment,
    locales: plan.locales, contentTypes,
  }));
  const lifecycle = { after: (stop) => cleanups.push(stop) };
  const { baseURL } = await startFoliolet(lifecycle, { seedDirectory }).catch((error) => {
    throw new OperationalError(`Foliolet did not start: ${error.message}`);
  });
  return {
    name: "Foliolet", space: remote.space, environment: remote.environment,
    managementURL: baseURL, deliveryURL: baseURL,
    managementToken: "offline-management-token", deliveryToken: "offline-delivery-token",
  };
}

/** Messages of other errors can contain requests, so only their origin is shown. */
function explain(error, signal) {
  if (signal?.aborted) return "The comparison was interrupted.";
  if (error instanceof OperationalError) return error.message;
  const frames = String(error?.stack).split("\n").filter((line) => /^\s+at /.test(line));
  return [`The comparison failed unexpectedly (${error?.name}).`, ...frames].join("\n");
}
