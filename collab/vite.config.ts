import { defineConfig } from "vitest/config";

export default defineConfig({
  // packages/ has no packages of its own.
  resolve: { dedupe: ["@blocknote/core"] },
  // One file with everything in it: the image has no node_modules.
  ssr: { noExternal: true },
  build: {
    ssr: "src/main.ts",
    target: "node22",
    rolldownOptions: { output: { entryFileNames: "collab.mjs", codeSplitting: false } },
    // Lists the licenses of everything in the bundle.
    license: { fileName: "licenses.md" },
  },
  // `make check` runs these next to the Go tests, which can keep every core busy.
  test: { testTimeout: 40_000 },
});
