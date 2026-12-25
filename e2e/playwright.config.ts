import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  // Only e2e/storage.sh has what this one needs.
  testIgnore: process.env.E2E_STORAGE ? [] : ["storage.spec.ts"],
  forbidOnly: Boolean(process.env.CI),
  // The tests share one installation and continue where the previous one stopped.
  workers: 1,
  // Longer than the defaults, which are not enough on a busy machine.
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: [["list"]],
  use: {
    ...devices["Desktop Chrome"],
    baseURL: process.env.PACETION_BASE_URL,
    viewport: { width: 1440, height: 900 },
    trace: "retain-on-failure",
  },
});
