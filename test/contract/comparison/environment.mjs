import { setTimeout as delay } from "node:timers/promises";
import { OperationalError, callRemote, sendRaw } from "./clients.mjs";

const cleanupAttempts = 5;
const localeCandidates = ["en-GB", "fr-FR", "de-DE", "ja-JP"];
const japaneseCandidates = ["ja", "ja-JP"];

const localeName = (run, code) => `Foliolet comparison ${run} (${code})`;
const available = (locale) => locale.contentDeliveryApi && locale.contentManagementApi;

/**
 * Reads the environment without changing it. Refuses an environment that others
 * could read as production, and tokens that cannot serve the comparison.
 */
export async function inspectEnvironment(target, timing, { japanese, fallback }) {
  const read = (api, path, query) => callRemote(
    () => sendRaw(target, api, path, { query }), { read: true, pause: timing.pause },
  );
  const environment = expectSuccess(await read("management", ""), "find the environment");
  const { aliases, aliasedEnvironment } = environment.sys;
  if (target.environment === "master" || aliasedEnvironment || aliases?.length) {
    throw new OperationalError("Refusing to write to the master environment or one that has an alias.");
  }
  expectSuccess(await read("delivery", "/locales"), "read the environment with the delivery token");
  if (target.previewToken) {
    expectSuccess(
      await read("preview", "/entries", { limit: "0" }), "read the environment with the preview token",
    );
  }
  const { items } = expectSuccess(
    await read("management", "/locales", { limit: "1000" }), "list the locales",
  );

  const locales = items.map((locale) => ({
    code: locale.code,
    ...(locale.default && { default: true }),
    ...(locale.fallbackCode && { fallback: locale.fallbackCode }),
    ...(locale.optional && { optional: true }),
  }));
  const defaultLocale = items.find((locale) => locale.default).code;
  const temporaryLocales = [];
  const plan = { locales, defaultLocale, temporaryLocales };
  const byCode = new Map(items.map((locale) => [locale.code.toLowerCase(), locale]));
  function addLocale(code) {
    const locale = { code, fallback: defaultLocale, optional: true };
    locales.push(locale);
    temporaryLocales.push(locale);
    return code;
  }

  if (japanese) {
    const existing = japaneseCandidates.map((code) => byCode.get(code.toLowerCase()))
      .find((locale) => locale && available(locale));
    const unused = japaneseCandidates.find((code) => !byCode.has(code.toLowerCase()));
    if (!existing && !unused) {
      throw new OperationalError("The search group needs a Japanese locale enabled for Delivery and Management.");
    }
    plan.japaneseLocale = existing?.code ?? addLocale(unused);
  }
  if (fallback) {
    const existing = items.find((locale) => locale.fallbackCode === defaultLocale && available(locale));
    const unused = localeCandidates.find((code) => !byCode.has(code.toLowerCase()));
    plan.fallbackLocale = existing?.code ?? temporaryLocales[0]?.code;
    if (!plan.fallbackLocale) {
      if (!unused) throw new OperationalError(`The environment needs a locale that falls back to ${defaultLocale}.`);
      plan.fallbackLocale = addLocale(unused);
    }
  }
  return plan;
}

/**
 * Creates the content types of the run, any missing locales, and
 * the Webhook if the run needs one.
 */
export async function provision(target, run, plan, { contentTypes, webhook }, { timing, signal }) {
  const write = async (action, path, options) => {
    signal?.throwIfAborted();
    const outcome = await callRemote(
      () => sendRaw(target, "management", path, options), { pause: timing.pause },
    );
    return expectSuccess(outcome, action);
  };
  for (const { code, fallback } of plan.temporaryLocales) {
    await write("create a locale", "/locales", {
      method: "POST",
      body: {
        name: localeName(run, code), code, fallbackCode: fallback,
        optional: true, contentDeliveryApi: true, contentManagementApi: true,
      },
    });
    await waitForLocale(target, code, { timing, signal });
  }
  for (const { id, ...definition } of contentTypes) {
    const { sys } = await write("create a content type", `/content_types/${id}`, {
      method: "PUT", body: definition,
    });
    await write("publish a content type", `/content_types/${id}/published`, {
      method: "PUT", headers: { "X-Contentful-Version": String(sys.version) },
    });
  }
  if (webhook) {
    const { id, ...definition } = webhook;
    await write("create a Webhook", `/webhook_definitions/${id}`, {
      method: "PUT", body: definition, spaceLevel: true,
    });
  }
}

async function waitForLocale(target, code, { timing, signal }) {
  const deadline = Date.now() + timing.settleAfterWrite;
  for (;;) {
    const outcome = await callRemote(
      () => sendRaw(target, "delivery", "/locales"), { read: true, pause: timing.pause },
    );
    if (outcome.body?.items?.some((locale) => locale.code === code)) return;
    if (Date.now() >= deadline) {
      throw new OperationalError("The created locale did not become available for delivery.");
    }
    await delay(timing.interval, undefined, { signal });
  }
}

/**
 * Deletes what the run may have created and returns the names of resources that
 * remain. The IDs contain the random run ID, so nothing else can match. Reading
 * each resource first also covers writes whose response was lost.
 */
export async function cleanUp(target, run, plan, { entryIDs, assetIDs, contentTypes, webhook }, timing) {
  const remaining = [];
  const manage = (path, options) => callRemote(
    () => sendRaw(target, "management", path, options), { read: true, pause: timing.pause },
  );
  async function remove(name, operation) {
    for (let attempt = 1; ; attempt++) {
      try {
        await operation();
        return;
      } catch (error) {
        if (!(error instanceof OperationalError)) throw error;
        if (attempt === cleanupAttempts) {
          remaining.push(name);
          return;
        }
        await delay(timing.pause * attempt);
      }
    }
  }
  async function removePublishable(path) {
    const current = await manage(path);
    if (current.status === 404) return;
    if (expectSuccess(current, "read a resource").sys.publishedVersion) {
      expectSuccess(await manage(`${path}/published`, { method: "DELETE" }), "unpublish a resource");
    }
    expectSuccess(await manage(path, { method: "DELETE" }), "delete a resource");
  }

  // Without the Webhook, the deletions below send no events.
  if (webhook) {
    await remove(`Webhook ${webhook.id}`, async () => {
      const path = `/webhook_definitions/${webhook.id}`;
      const outcome = await manage(path, { method: "DELETE", spaceLevel: true });
      if (outcome.status !== 404) expectSuccess(outcome, "delete a Webhook");
    });
  }
  for (const id of entryIDs) {
    await remove(`entry ${id}`, () => removePublishable(`/entries/${id}`));
  }
  for (const id of assetIDs) {
    await remove(`asset ${id}`, () => removePublishable(`/assets/${id}`));
  }
  for (const { id } of contentTypes) {
    await remove(`content type ${id}`, () => removePublishable(`/content_types/${id}`));
  }
  for (const { code } of plan.temporaryLocales) {
    const name = localeName(run, code);
    await remove(`locale "${name}"`, async () => {
      const { items } = expectSuccess(
        await manage("/locales", { query: { limit: "1000" } }), "list the locales",
      );
      for (const locale of items.filter((locale) => locale.code === code && locale.name === name)) {
        expectSuccess(await manage(`/locales/${locale.sys.id}`, { method: "DELETE" }), "delete a locale");
      }
    });
  }
  return remaining;
}

function expectSuccess(outcome, action) {
  if (outcome.status >= 200 && outcome.status < 300) return outcome.body;
  throw new OperationalError(`Contentful could not ${action} (${outcome.status}).`);
}
