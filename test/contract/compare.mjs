import { deliveryVariable, main, managementVariable } from "./comparison/run.mjs";

const env = { ...process.env };
// The local Foliolet process inherits the environment and needs no credentials.
delete process.env[managementVariable];
delete process.env[deliveryVariable];

// The first signal stops the comparison and lets it delete its remote resources.
const controller = new AbortController();
for (const name of ["SIGINT", "SIGTERM"]) {
  process.once(name, () => controller.abort());
}

process.exitCode = await main({
  args: process.argv.slice(2), env, signal: controller.signal, print: (text) => console.log(text),
});
