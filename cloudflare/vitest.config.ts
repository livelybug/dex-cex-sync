import { defineConfig } from "vitest/config";

export default defineConfig({
  resolve: {
    alias: {
      // The workers runtime module is not available in Node; the tests run
      // against a minimal stub of the base classes only.
      "cloudflare:workers": new URL("./test/cloudflare-workers.ts", import.meta.url).pathname,
    },
  },
  test: {
    include: ["src/**/*.test.ts"],
  },
});
