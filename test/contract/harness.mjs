import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";
import { createClient as createDeliveryClient } from "contentful";
import { createClient as createManagementClient } from "contentful-management";

export async function startFoliolet(t, {
  seedDirectory, importFile, webhooks, databaseFile, resetDatabase, assetFiles, publicURL, preview,
  signingSecret, withoutSeed, warnIgnoredImageParams,
} = {}) {
  const binary = process.env.FOLIOLET_BIN;
  if (!binary) {
    throw new Error("Set FOLIOLET_BIN to a built Foliolet executable");
  }

  const needsEmptySeed = !(seedDirectory || importFile || withoutSeed);
  const temporaryDirectory = needsEmptySeed || webhooks
    ? await mkdtemp(join(tmpdir(), "foliolet-contract-"))
    : undefined;
  let stop;
  t.after(async () => {
    try {
      await stop?.();
    } finally {
      if (temporaryDirectory) {
        await rm(temporaryDirectory, { recursive: true, force: true });
      }
    }
  });
  if (needsEmptySeed) {
    const emptySeed = {
      version: 1,
      space: "fixtures",
      environment: "main",
      locales: [{ code: "en-US", default: true }],
      contentTypes: [],
    };
    await writeFile(join(temporaryDirectory, "seed.json"), JSON.stringify(emptySeed));
  }

  const args = ["serve", "--addr", "127.0.0.1:0"];
  if (preview) {
    args.push("--preview-addr", "127.0.0.1:0");
  }
  if (importFile) {
    args.push("--import", importFile);
  } else if (!withoutSeed) {
    args.push("--seed", seedDirectory ?? temporaryDirectory);
  }
  if (assetFiles) {
    args.push("--asset-files", assetFiles);
  }
  if (publicURL) {
    args.push("--public-url", publicURL);
  }
  if (warnIgnoredImageParams) {
    args.push("--warn-ignored-image-params");
  }
  if (databaseFile) {
    args.push("--database", databaseFile);
  }
  if (resetDatabase) {
    args.push("--reset-database");
  }
  if (webhooks) {
    const config = join(temporaryDirectory, "webhooks.json");
    await writeFile(config, JSON.stringify(webhooks));
    args.push("--webhooks", config);
  }
  const env = { ...process.env };
  delete env.FOLIOLET_WEBHOOK_SIGNING_SECRET;
  if (signingSecret !== undefined) {
    env.FOLIOLET_WEBHOOK_SIGNING_SECRET = signingSecret;
  }
  const child = spawn(resolve(binary), args, { env, stdio: ["ignore", "pipe", "pipe"] });
  const closed = new Promise((resolveExit) => {
    child.once("close", (code, signal) => resolveExit({ code, signal }));
  });
  let stderr = "";
  child.stderr.setEncoding("utf8").on("data", (chunk) => {
    stderr = (stderr + chunk).slice(-8192);
  });
  let stopping;
  stop = () => {
    stopping ??= stopProcess(child, closed);
    return stopping;
  };

  const address = new Promise((ready, fail) => {
    child.once("error", fail);
    child.once("close", (code, signal) => {
      fail(new Error(`Foliolet exited before readiness (${code ?? signal}): ${stderr}`));
    });
    const lines = createInterface({ input: child.stdout });
    let previewURL;
    lines.on("line", (line) => {
      const match = /^FOLIOLET_(PREVIEW_)?ADDR=(127\.0\.0\.1:\d+)$/.exec(line);
      if (match?.[1]) {
        previewURL = new URL(`http://${match[2]}`);
      } else if (match) {
        ready({ baseURL: new URL(`http://${match[2]}`), previewURL });
      }
    });
  });
  const { baseURL, previewURL } = await Promise.race([
    address,
    delay(5000, undefined, { ref: false }).then(() => {
      throw new Error(`Foliolet did not report readiness: ${stderr}`);
    }),
  ]);
  // Stderr is a separate pipe, so its lines can arrive after readiness. It is
  // complete only once the process has stopped.
  const stopAndReadStderr = async () => {
    await stop();
    return stderr;
  };
  return { baseURL, previewURL, stop, stopAndReadStderr };
}

async function stopProcess(child, closed) {
  if (child.exitCode !== null || child.signalCode !== null) {
    return closed;
  }
  child.kill("SIGTERM");
  const exit = await Promise.race([closed, delay(6000, null, { ref: false })]);
  if (exit) {
    return exit;
  }
  child.kill("SIGKILL");
  await closed;
  throw new Error("Foliolet required SIGKILL after the shutdown deadline");
}

export function createClients(baseURL, {
  space = "fixtures", environment = "main", managementType = "plain",
} = {}) {
  assert.equal(baseURL.protocol, "http:");
  assert.equal(baseURL.hostname, "127.0.0.1");
  const connection = {
    host: baseURL.host,
    insecure: true,
    proxy: false,
    retryOnError: false,
    timeout: 5000,
  };
  return {
    delivery: createDeliveryClient({
      ...connection, space, environment, accessToken: "offline-delivery-token",
    }),
    management: createManagementClient({
      ...connection, hostUpload: baseURL.host, accessToken: "offline-management-token",
    }, {
      type: managementType, defaults: { spaceId: space, environmentId: environment },
    }),
  };
}

export async function request(baseURL, path, options) {
  const url = new URL(path, baseURL);
  assert.equal(url.origin, baseURL.origin, "contract requests must use the local server");
  return fetch(url, {
    signal: AbortSignal.timeout(5000),
    ...options,
    redirect: "error",
  });
}

export function assertContractEqual(raw, sdk, project = (value) => value) {
  assert.deepEqual(project(sdk), project(raw));
}
