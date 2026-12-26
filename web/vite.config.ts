import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

const server = process.env.PACETION_DEV_SERVER ?? "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // packages/ has no packages of its own.
  resolve: { dedupe: ["@blocknote/core"] },
  build: {
    // Inlined assets would need data: URLs that the Content-Security-Policy refuses.
    assetsInlineLimit: 0,
    // Lists the licenses of everything in the bundle.
    license: { fileName: "licenses.md" },
  },
  // packages/ is next to this folder.
  server: { proxy: { "/api": { target: server, ws: true } }, fs: { allow: [".."] } },
  // `make check` runs these next to the Go tests, which can keep every core busy.
  test: { environment: "jsdom", setupFiles: "src/test/setup.ts", restoreMocks: true, testTimeout: 40_000 },
});
