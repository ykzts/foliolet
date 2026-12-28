import { coverPath, deliveryOrigin } from "./foliolet.mjs";

export default {
  // Keep Next.js from generating a nested AGENTS.md in this example.
  agentRules: false,
  experimental: { agentUpgrade: false },
  async rewrites() {
    return [{ source: coverPath, destination: deliveryOrigin + coverPath }];
  },
};
